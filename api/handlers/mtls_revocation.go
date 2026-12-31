package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
	"github.com/hhftechnology/middleware-manager/util"
)

// DataSources is the part of the configuration manager that finds Traefik's
// API.
type DataSources interface {
	GetActiveDataSourceConfig() (models.DataSourceConfig, error)
	GetDataSources() map[string]models.DataSourceConfig
}

// RevocationStatus says whether Traefik refuses the revoked certificates yet.
type RevocationStatus struct {
	// State is none, recorded, pending, enforced or unchecked.
	State   string `json:"state"`
	Message string `json:"message"`
	// Middlewares counts the mtlswhitelist middlewares Traefik runs.
	Middlewares int `json:"middlewares"`
	// Failing names the ones Traefik reports as not working.
	Failing []string `json:"failing"`
	// Pending lists the clients whose revocation Traefik has not loaded.
	Pending []string `json:"pending"`
	// Checked names the Traefik data sources read, the only instances the
	// answer covers.
	Checked []string `json:"checked"`
}

// RevocationNone: no certificate is revoked, so there is nothing to refuse.
const RevocationNone = "none"

// The answers GET /api/mtls/revocation gives, one per state.
const (
	revocationNoneMessage          = "No certificate is revoked."
	revocationRecordedMessage      = "Traefik keeps accepting revoked certificates: its static configuration does not load " + services.RevocationPluginModule + " " + services.RevocationPluginVersion + " or later, the only mtlswhitelist build that refuses them."
	revocationEnforcedMessage      = "Traefik refuses every revoked certificate on the instances checked: each mtlswhitelist middleware they run lists them. A Traefik that is not a data source here is not checked: "
	revocationPendingMessage       = "Traefik has not loaded every revocation yet. It usually does within a few seconds of the next configuration refresh."
	revocationNoMiddleware         = "Traefik runs no mtlswhitelist middleware, so nothing refuses revoked certificates yet. Turn on mutual TLS for a resource. If it is on already, check that Traefik's static configuration loads the plugin under the key mtlswhitelist in experimental.plugins: a middleware is found only under that name."
	revocationFailingMessage       = "Traefik reports these mtlswhitelist middlewares as not working, so they refuse nothing: "
	revocationRestartMessage       = "Traefik started before its static configuration last changed, so it may still run an older mtlswhitelist build that ignores revocations. Restart Traefik so it loads " + services.RevocationPluginModule + " " + services.RevocationPluginVersion + "."
	revocationConfigChangedMessage = "Traefik's static configuration changed while it was being checked, so it is not known which mtlswhitelist build Traefik runs. Check again in a few seconds."
	revocationUncheckedMessage     = "Traefik's API could not be read, so it is not known whether Traefik has loaded the revocations. Check the Traefik data source."
	// revocationRecordedOnMessage names the Traefik instances whose own
	// static configuration loads no build that refuses revoked certificates.
	revocationRecordedOnMessage = "These Traefik instances keep accepting revoked certificates: their static configuration does not load " + services.RevocationPluginModule + " " + services.RevocationPluginVersion + " or later: "
	// revocationUnknownBuildMessage names the Traefik instances whose static
	// configuration Middleware Manager cannot read, so it cannot tell which
	// plugin build they run.
	revocationUnknownBuildMessage = "Middleware Manager cannot tell which mtlswhitelist build these Traefik instances run, so it does not count them as refusing revoked certificates. Each Traefik loads its plugin from its own static configuration: in Settings, give each Traefik data source the static configuration file it loads, in the folder of Middleware Manager's own. Not known: "
)

// GetRevocationStatus reads back from Traefik whether it refuses the revoked
// certificates, so a revocation is shown as done only once it is.
func (h *MTLSHandler) GetRevocationStatus(w http.ResponseWriter, r *http.Request) {
	httpjson.Write(w, http.StatusOK, h.cachedRevocationStatus(r.Context()))
}

// revocationStatusTTL is how long one answer is reused. Each answer reads
// Traefik's API once per instance and its static configuration, so a page
// that polls, or many open at once, would otherwise turn every request into
// that many calls to Traefik.
const revocationStatusTTL = 3 * time.Second

// revocationCache holds the last answer and lets requests that arrive while
// one is being worked out share it.
type revocationCache struct {
	mu     sync.Mutex
	answer RevocationStatus
	at     time.Time
	valid  bool
	// generation counts the changes that made an answer wrong. An answer
	// worked out before a change is neither kept nor shared after it, so a
	// revocation is never reported as refused from a check that ran before
	// it was recorded.
	generation uint64
	flights    singleflight.Group
}

// cachedRevocationStatus answers from the last status when it is recent and
// otherwise works it out once for every request waiting on it.
func (h *MTLSHandler) cachedRevocationStatus(ctx context.Context) RevocationStatus {
	c := &h.revocation
	c.mu.Lock()
	if c.valid && time.Since(c.at) < revocationStatusTTL {
		answer := c.answer
		c.mu.Unlock()
		return answer
	}
	generation := c.generation
	c.mu.Unlock()

	// Detached from the request that happens to start the work, so one
	// caller going away does not fail the others waiting on the same answer.
	// The key carries the generation, so a request that arrives after a
	// change starts its own check rather than joining one begun before it.
	work := context.WithoutCancel(ctx)
	key := "status-" + strconv.FormatUint(generation, 10)
	value, _, _ := c.flights.Do(key, func() (any, error) {
		answer := h.revocationStatus(work)
		c.mu.Lock()
		if c.generation == generation {
			c.answer, c.at, c.valid = answer, time.Now(), true
		}
		c.mu.Unlock()
		return answer, nil
	})
	return value.(RevocationStatus)
}

// forgetRevocationStatus drops the cached answer, after a change that makes
// it wrong: a revocation, a new authority or a deleted one. A check already
// under way may still answer the requests that joined it, but its answer is
// not kept for later ones.
func (h *MTLSHandler) forgetRevocationStatus() {
	h.revocation.mu.Lock()
	h.revocation.valid = false
	h.revocation.generation++
	h.revocation.mu.Unlock()
}

func (h *MTLSHandler) revocationStatus(ctx context.Context) RevocationStatus {
	status := RevocationStatus{Failing: []string{}, Pending: []string{}, Checked: []string{}}
	serials, err := services.ActiveRevokedSerials(h.DB)
	if err != nil {
		slog.Warn("the revoked certificates could not be read", "error", err)
		status.State, status.Message = services.RevocationUnchecked, revocationUncheckedMessage
		return status
	}
	if len(serials) == 0 {
		status.State, status.Message = RevocationNone, revocationNoneMessage
		return status
	}
	instances := h.traefikInstances()
	if len(instances) == 0 {
		if !h.pluginEnforcesRevocation() {
			status.State, status.Message = services.RevocationRecorded, revocationRecordedMessage
			return status
		}
		slog.Warn("traefik's middlewares could not be read to confirm a revocation", "error", errNoTraefikSource)
		status.State, status.Message = services.RevocationUnchecked, revocationUncheckedMessage
		return status
	}

	var missing []string
	for _, instance := range instances {
		if strings.TrimSpace(instance.Source.URL) == "" {
			missing = append(missing, instance.Name)
		}
	}
	if len(missing) > 0 {
		status.State = services.RevocationUnchecked
		status.Message = "Revocations could not be confirmed. Set the API URL for these Traefik data sources: " + strings.Join(missing, ", ") + "."
		return status
	}

	// Each Traefik loads its plugin build from its own static configuration,
	// so each is checked against the file it loads.
	builds := make([]pluginBuild, len(instances))
	var notLoaded []string
	for i, instance := range instances {
		builds[i] = h.pluginBuildOf(instance, len(instances))
		if builds[i].known && !builds[i].ready {
			notLoaded = append(notLoaded, instance.Name)
		}
	}
	if len(notLoaded) > 0 {
		status.State = services.RevocationRecorded
		status.Message = revocationRecordedMessage
		if len(instances) > 1 {
			status.Message = revocationRecordedOnMessage + strings.Join(notLoaded, ", ") + "."
		}
		return status
	}

	loads, checked, err := h.readRevocationLoads(ctx, instances)
	status.Checked = append(status.Checked, checked...)
	if err != nil {
		slog.Warn("traefik's middlewares could not be read to confirm a revocation", "error", err)
		status.State, status.Message = services.RevocationUnchecked, revocationUncheckedMessage
		return status
	}
	var load services.RevocationLoad
	for _, one := range loads {
		load.Add(one)
	}
	status.Middlewares = load.Middlewares
	status.Failing = append(status.Failing, load.Failing...)

	owners := h.revokedClientsBySerial()
	pendAll := func(state, message string) RevocationStatus {
		for _, serial := range serials {
			if id, ok := owners[serial]; ok {
				status.Pending = append(status.Pending, id)
			}
		}
		status.State, status.Message = state, message
		return status
	}
	// Each static configuration is read again now that Traefik has
	// answered. A file replaced, and Traefik restarted on it, while the API
	// was read would otherwise be judged by the file read before: the start
	// times would match each other and the earlier file, and an older build
	// that echoes the serials would pass for one that refuses them.
	for i, instance := range instances {
		if again := h.pluginBuildOf(instance, len(instances)); !again.same(builds[i]) {
			return pendAll(services.RevocationPending, revocationConfigChangedMessage)
		}
	}
	// A Traefik whose static configuration is not known may run any build,
	// and an older build echoes the serials while refusing none.
	var unknown, stale []string
	for i, instance := range instances {
		switch {
		case !builds[i].known:
			unknown = append(unknown, instance.Name)
		// Traefik loads a plugin build only when it starts. A Traefik that
		// started before its static configuration last changed may still
		// run the build named before.
		case loads[i].StartedBefore(builds[i].changed):
			stale = append(stale, instance.Name)
		}
	}
	if len(unknown) > 0 {
		return pendAll(services.RevocationPending, revocationUnknownBuildMessage+strings.Join(unknown, ", ")+".")
	}
	if len(stale) > 0 {
		message := revocationRestartMessage
		if len(instances) > 1 {
			message += " Traefik instances to restart: " + strings.Join(stale, ", ") + "."
		}
		return pendAll(services.RevocationPending, message)
	}
	// Each Traefik must list every serial itself: a Traefik with no working
	// mtlswhitelist middleware refuses nothing, whatever another one lists.
	var bare []string
	for i, instance := range instances {
		if loads[i].Middlewares == 0 {
			bare = append(bare, instance.Name)
		}
	}
	for _, serial := range serials {
		if carriedByAll(loads, serial) {
			continue
		}
		if id, ok := owners[serial]; ok {
			status.Pending = append(status.Pending, id)
		}
		status.State = services.RevocationPending
	}
	switch {
	case status.State == "":
		status.State, status.Message = services.RevocationEnforced, revocationEnforcedMessage+strings.Join(status.Checked, ", ")+"."
	case len(load.Failing) > 0:
		status.Message = revocationFailingMessage + strings.Join(load.Failing, ", ") + ". Check Traefik's log."
	case len(bare) > 0:
		status.Message = revocationNoMiddleware
		if len(instances) > 1 {
			status.Message += " Traefik instances without one: " + strings.Join(bare, ", ") + "."
		}
	default:
		status.Message = revocationPendingMessage
	}
	return status
}

// carriedByAll reports whether every Traefik lists the serial.
func carriedByAll(loads []services.RevocationLoad, serial string) bool {
	for _, one := range loads {
		if !one.Carries(serial) {
			return false
		}
	}
	return len(loads) > 0
}

// revocationCapable reports whether every Traefik loads a build that refuses
// revoked certificates, judged from the same static configuration files as
// the revocation status. With no Traefik data source, Middleware Manager's
// own static configuration is the one asked.
func (h *MTLSHandler) revocationCapable() bool {
	instances := h.traefikInstances()
	if len(instances) == 0 {
		return h.pluginEnforcesRevocation()
	}
	for _, instance := range instances {
		if build := h.pluginBuildOf(instance, len(instances)); !build.known || !build.ready {
			return false
		}
	}
	return true
}

// traefikInstances lists every data source that reads a Traefik's own API.
// An active source that cannot be read is not a Traefik to check; the named
// sources still are.
func (h *MTLSHandler) traefikInstances() []services.TraefikInstance {
	if h.Sources == nil {
		return nil
	}
	active, _ := h.Sources.GetActiveDataSourceConfig()
	return services.TraefikAPISources(active, h.Sources.GetDataSources())
}

// pluginBuild is what one Traefik's static configuration says about the
// mtlswhitelist build it loads.
type pluginBuild struct {
	// known: the file was found and read, so the build is known.
	known bool
	// ready: the file loads HHF Technology's build, new enough to refuse
	// revoked certificates.
	ready bool
	// changed is when the file last changed.
	changed time.Time
}

// same reports whether two readings of a static configuration agree.
func (b pluginBuild) same(other pluginBuild) bool {
	return b.known == other.known && b.ready == other.ready && b.changed.Equal(other.changed)
}

// pluginBuildOf reads the static configuration one Traefik loads. A data
// source names its own file; with a single Traefik, Middleware Manager's own
// static configuration counts as that Traefik's. With several, one file
// cannot speak for all of them, so a Traefik that names none is not known.
func (h *MTLSHandler) pluginBuildOf(instance services.TraefikInstance, instances int) pluginBuild {
	path, shared := "", false
	switch own := strings.TrimSpace(instance.Source.StaticConfigPath); {
	case own != "":
		resolved, err := util.ContainedPath(h.staticConfigRoot, own)
		if err != nil || !util.HasExtension(resolved, staticConfigExtensions...) {
			slog.Warn("a data source's static configuration file is not in the static configuration folder", "data_source", instance.Name)
			return pluginBuild{}
		}
		path = resolved
	case instances == 1:
		path, shared = h.staticConfigPath(), true
	default:
		return pluginBuild{}
	}
	content, changed, err := readStable(filepath.Clean(path))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Middleware Manager's own static configuration is the one it
		// installs the plugin into: without it, no build that refuses
		// revoked certificates is set up.
		return pluginBuild{known: shared}
	case err != nil:
		slog.Warn("a Traefik static configuration could not be read for the revocation check", "data_source", instance.Name, "error", err)
		return pluginBuild{}
	}
	installed, version, module := pluginInYAML(content, "mtlswhitelist")
	return pluginBuild{
		known:   true,
		ready:   services.MTLSPluginState(installed, module, version) == services.MTLSPluginReady,
		changed: changed,
	}
}

// errFileChanged is returned when a file changed while it was being read.
var errFileChanged = errors.New("the file changed while it was read")

// errNoChangeTime is returned where the platform does not tell when a file's
// status last changed.
var errNoChangeTime = errors.New("the file's change time cannot be read on this platform")

// readStable reads a file and the time it last changed from one open file,
// and checks that the path still names the same, unchanged file afterwards.
// A file replaced or rewritten during the read gives errFileChanged, so the
// build it declares is never paired with the time of another version. The
// time is the later of the modification time and the status change time:
// tools such as cp -p, rsync -a and tar set an older modification time, but
// none can set the status change time.
func readStable(path string) ([]byte, time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	before, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	content, err := io.ReadAll(f)
	if err != nil {
		return nil, time.Time{}, err
	}
	after, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, errFileChanged
	}
	changed, ok := statusChangeTime(before)
	if !ok {
		return nil, time.Time{}, errNoChangeTime
	}
	changedAfter, _ := statusChangeTime(after)
	if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) || !changedAfter.Equal(changed) ||
		after.Size() != before.Size() || int64(len(content)) != before.Size() {
		return nil, time.Time{}, errFileChanged
	}
	if before.ModTime().After(changed) {
		changed = before.ModTime()
	}
	return content, changed, nil
}

// readRevocationLoads asks every Traefik which serials its mtlswhitelist
// middlewares list, one answer per Traefik in order, and names the ones it
// read. One Traefik that cannot be read leaves the answer unknown, since it
// may be the one still accepting a certificate.
func (h *MTLSHandler) readRevocationLoads(ctx context.Context, instances []services.TraefikInstance) ([]services.RevocationLoad, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	loads := make([]services.RevocationLoad, 0, len(instances))
	checked := make([]string, 0, len(instances))
	for _, instance := range instances {
		client := h.Client
		if client == nil {
			client = services.ClientFor(instance.Source)
		}
		one, err := services.ReadRevocationLoad(ctx, client, instance.Source)
		if err != nil {
			return nil, checked, fmt.Errorf("the Traefik data source %q: %w", instance.Name, err)
		}
		loads = append(loads, one)
		checked = append(checked, instance.Name)
	}
	return loads, checked, nil
}

// revokedClientsBySerial maps each revoked client still listed to its id.
func (h *MTLSHandler) revokedClientsBySerial() map[string]string {
	owners := map[string]string{}
	clients, err := h.CertGenerator.GetClients()
	if err != nil {
		slog.Warn("the client certificates could not be read", "error", err)
		return owners
	}
	for _, c := range clients {
		if c.Revoked && c.Serial != "" {
			owners[c.Serial] = c.ID
		}
	}
	return owners
}

type revocationError string

func (e revocationError) Error() string { return string(e) }

// errNoTraefikSource: no data source reads Traefik's API.
const errNoTraefikSource = revocationError("no data source reads Traefik's API")
