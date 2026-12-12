package config

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/hhftechnology/middleware-manager/database"
)

// shippedTemplateRepair is a template row an earlier release wrote with a
// configuration that cannot work, and the configuration that replaces it.
type shippedTemplateRepair struct {
	id     string
	typ    string
	broken []string
	fixed  string
}

// shippedTemplateRepairs lists the chains earlier releases stored with every
// reference pointed at the file provider (#93). The file provider holds none
// of this service's middlewares unless ENABLE_FILE_CONFIG is on, so Traefik
// dropped the chain and every router it was assigned to. The security chain
// also named ip-whitelist, a template that no longer exists; a templates file
// an earlier release wrote into the configuration directory still carries that
// name without the suffix, so that form is repaired too.
var shippedTemplateRepairs = []shippedTemplateRepair{
	{
		id:     "mcp-security-chain",
		typ:    "chain",
		broken: []string{`{"middlewares":["mcp-cors-headers@file","mcp-redirect-regex@file","mcp-auth@file"]}`},
		fixed:  `{"middlewares":["mcp-cors-headers","mcp-redirect-regex","mcp-auth"]}`,
	},
	{
		id:  "security-chain",
		typ: "chain",
		broken: []string{
			`{"middlewares":["rate-limit@file","ip-whitelist@file"]}`,
			`{"middlewares":["rate-limit","ip-whitelist"]}`,
		},
		fixed: `{"middlewares":["rate-limit","ip-allowlist"]}`,
	},
}

// repairShippedTemplates rewrites a stored template that still holds exactly
// the broken configuration an earlier release wrote. Such a row was never
// edited, so bringing it up to date changes nothing the operator chose. A row
// that differs in any way, by type or by configuration, is the operator's and
// is left alone.
func repairShippedTemplates(db *database.DB) error {
	for _, repair := range shippedTemplateRepairs {
		var typ, stored string
		err := db.QueryRow(`SELECT type, config FROM middlewares WHERE id = ?`, repair.id).Scan(&typ, &stored)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to read template %s for repair: %w", repair.id, err)
		}
		if typ != repair.typ || !matchesAny(stored, repair.broken) {
			continue
		}
		if _, err := db.Exec(`UPDATE middlewares SET config = ? WHERE id = ?`, repair.fixed, repair.id); err != nil {
			return fmt.Errorf("failed to repair template %s: %w", repair.id, err)
		}
		slog.Info("repaired a shipped template whose chain pointed at the file provider", "middleware", repair.id)
	}
	return nil
}

// matchesAny reports whether a stored configuration is one of the given forms.
func matchesAny(stored string, forms []string) bool {
	for _, form := range forms {
		if sameConfig(stored, form) {
			return true
		}
	}
	return false
}

// sameConfig reports whether two stored configurations decode to the same
// value, so a difference in key order or spacing does not count as an edit.
func sameConfig(stored, want string) bool {
	var a, b interface{}
	if json.Unmarshal([]byte(stored), &a) != nil || json.Unmarshal([]byte(want), &b) != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}
