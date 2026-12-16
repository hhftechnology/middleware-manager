package services

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// connectionTestTimeout bounds a connection test that its caller did not
// bound itself.
const connectionTestTimeout = 5 * time.Second

// connectionTestBodyLimit is how much of a data source's answer is read to
// check that it is the answer expected. Pangolin's configuration for a large
// install is well under this.
const connectionTestBodyLimit = 10 << 20

// ConnectionError is a failed connection test. Reason is safe to show to
// whoever asked for the test: it says what kind of failure it was without the
// address, the answer's body or anything else from the data source. Error
// adds the underlying error, for the log.
type ConnectionError struct {
	Reason string
	err    error
}

func (e *ConnectionError) Error() string {
	if e.err == nil {
		return e.Reason
	}
	return e.Reason + ": " + e.err.Error()
}

func (e *ConnectionError) Unwrap() error { return e.err }

// ErrUnsupportedDataSource marks a connection test that was not tried,
// because the data source's type is not one this service reaches. It is a
// fault in the request, not in the data source.
var ErrUnsupportedDataSource = errors.New("unsupported data source type")

// ConnectionProblem returns the reason a connection test failed, in words
// safe to return in a response.
func ConnectionProblem(err error) string {
	var connErr *ConnectionError
	if errors.As(err, &connErr) {
		return connErr.Reason
	}
	return "the data source could not be reached"
}

// reachFailure names the kind of failure a request to a data source met.
func reachFailure(err error) *ConnectionError {
	var dnsErr *net.DNSError
	var netErr net.Error
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verification *tls.CertificateVerificationError
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return &ConnectionError{Reason: "the data source did not answer in time", err: err}
	case errors.As(err, &dnsErr):
		return &ConnectionError{Reason: "the data source's host name could not be found", err: err}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &ConnectionError{Reason: "the data source refused the connection", err: err}
	case errors.As(err, &unknownAuthority), errors.As(err, &hostname), errors.As(err, &invalid), errors.As(err, &verification):
		return &ConnectionError{Reason: "the data source's TLS certificate could not be verified", err: err}
	default:
		return &ConnectionError{Reason: "the data source could not be reached", err: err}
	}
}

// testDataSourceConnection asks the data source for what real traffic asks it
// for and checks that the answer is that: Pangolin's configuration as a JSON
// object, or Traefik's version. Another service answering 200 on the same
// address, a login page for example, fails the test.
func (cm *ConfigManager) testDataSourceConnection(ctx context.Context, config models.DataSourceConfig) error {
	client := HTTPClientWithTimeout(connectionTestTimeout)

	var url string
	switch config.Type {
	case models.PangolinAPI:
		// Use the same health-check endpoint as API handler; Pangolin does not expose /status
		url = config.URL + "/traefik-config"
	case models.TraefikAPI:
		url = config.URL + "/api/version"
	default:
		return &ConnectionError{Reason: fmt.Sprintf("the data source type %q is not supported", config.Type), err: ErrUnsupportedDataSource}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return &ConnectionError{Reason: "the data source's address is not valid", err: err}
	}

	applyDataSourceCredentials(req, config)

	resp, err := client.Do(req)
	if err != nil {
		return reachFailure(err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return &ConnectionError{Reason: fmt.Sprintf("the data source refused the credentials (status %d)", resp.StatusCode)}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return &ConnectionError{Reason: fmt.Sprintf("the data source answered with status %d", resp.StatusCode)}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, connectionTestBodyLimit+1))
	if err != nil {
		return reachFailure(err)
	}
	if len(raw) > connectionTestBodyLimit {
		return &ConnectionError{Reason: "the data source's answer is larger than expected"}
	}
	var answer map[string]json.RawMessage
	if err := json.Unmarshal(raw, &answer); err != nil || answer == nil {
		return &ConnectionError{Reason: "the data source's answer is not the JSON expected; check that the address is the right service"}
	}
	if config.Type == models.TraefikAPI {
		if _, ok := answer["Version"]; !ok {
			return &ConnectionError{Reason: "the data source's answer is not Traefik's version; check that the address is Traefik's API"}
		}
	}
	return nil
}

// TestDataSourceConnectionContext tests a connection within ctx, which is the
// request's when a request asked for the test, so the test ends when the
// request does.
func (cm *ConfigManager) TestDataSourceConnectionContext(ctx context.Context, config models.DataSourceConfig) error {
	ctx, cancel := context.WithTimeout(ctx, connectionTestTimeout)
	defer cancel()
	return cm.testDataSourceConnection(ctx, config)
}
