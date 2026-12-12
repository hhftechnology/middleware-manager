package services

import (
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// middlewareRecord is one row of the middlewares table together with the name
// Traefik resolves it by.
//
// The row's id is the object name, sanitised: a template's id is already a
// slug ("rate-limit") and a middleware created in the UI carries a generated
// hexadecimal id, so both are names Traefik accepts. The display name is not —
// it is written for a person to read, so it holds spaces and capitals, and a
// configuration keyed by it declares middlewares no reference can resolve.
type middlewareRecord struct {
	ID         string
	Name       string
	Type       string
	ObjectName string
	Config     map[string]interface{}
}

// loadMiddlewareRecords reads every middleware this service owns and returns
// the records together with an index for resolving a reference written by
// hand, by an older version or by the UI.
//
// The index maps a display name, an id and their sanitised forms to the object
// name, so a chain stored as ["Allow List", "rate-limit"] resolves whichever
// form it holds. A row whose id sanitises to nothing is left out: emitting it
// would declare a middleware under a name no reference can match.
func loadMiddlewareRecords(db *database.DB, notices *logging.Notices) ([]middlewareRecord, map[string]string, error) {
	rows, err := db.Query("SELECT id, name, type, config FROM middlewares")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch middlewares: %w", err)
	}
	defer rows.Close()

	var records []middlewareRecord
	for rows.Next() {
		var id, name, typ, configStr string
		if err := rows.Scan(&id, &name, &typ, &configStr); err != nil {
			return nil, nil, fmt.Errorf("failed to scan a middleware row: %w", err)
		}

		objectName := util.TraefikObjectName(id)
		if objectName == "" {
			notice(notices, "middleware-name:"+id, "a middleware is left out because its id has no character Traefik accepts in a name; recreate it",
				slog.String("middleware", name), slog.String("id", id))
			continue
		}

		var config map[string]interface{}
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			notice(notices, "middleware-config:"+id, "a middleware is left out because its stored configuration is not valid JSON; save it again in the middlewares screen",
				slog.String("middleware", name), slog.String("id", id), slog.String("error", err.Error()))
			continue
		}

		records = append(records, middlewareRecord{
			ID:         id,
			Name:       name,
			Type:       typ,
			ObjectName: objectName,
			Config:     config,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("failed to read the middlewares table: %w", err)
	}

	return records, buildReferenceIndex(records), nil
}

// buildReferenceIndex maps every form a reference can take to the object name.
//
// Display names are written first and ids second, so an id wins wherever a
// display name collides with one: the id is the authoritative reference.
func buildReferenceIndex(records []middlewareRecord) map[string]string {
	index := make(map[string]string, len(records)*4)
	for _, rec := range records {
		index[rec.Name] = rec.ObjectName
		if sanitised := util.TraefikObjectName(rec.Name); sanitised != "" {
			index[sanitised] = rec.ObjectName
		}
	}
	for _, rec := range records {
		index[rec.ID] = rec.ObjectName
		index[rec.ObjectName] = rec.ObjectName
	}
	return index
}

// chainReferences returns the entries of a chain middleware's middlewares
// list, in order, or nil for any other middleware type.
func chainReferences(rec middlewareRecord) []string {
	if rec.Type != "chain" {
		return nil
	}
	raw, ok := rec.Config["middlewares"].([]interface{})
	if !ok {
		return nil
	}
	refs := make([]string, 0, len(raw))
	for _, entry := range raw {
		if ref, ok := entry.(string); ok && ref != "" {
			refs = append(refs, ref)
		}
	}
	return refs
}

// resolveChainConfig returns a chain's configuration with every reference
// rewritten to the name Traefik resolves.
//
// A reference carrying a provider suffix is left alone: "chain-internal@file"
// names a middleware another provider owns, and rewriting it would break a
// reference that already works. A reference this service does not own is kept
// as written, sanitised, so the operator sees in Traefik's own error which
// name went unresolved instead of seeing the chain silently shrink.
func resolveChainConfig(rec middlewareRecord, index map[string]string) map[string]interface{} {
	refs := chainReferences(rec)
	if refs == nil {
		return rec.Config
	}

	resolved := make([]interface{}, 0, len(refs))
	for _, ref := range refs {
		resolved = append(resolved, resolveMiddlewareReference(ref, index))
	}

	// Copy the map so the record keeps the stored configuration and two
	// renders of the same chain cannot observe each other's rewrites.
	out := make(map[string]interface{}, len(rec.Config))
	for k, v := range rec.Config {
		out[k] = v
	}
	out["middlewares"] = resolved
	return out
}

// resolveMiddlewareReference maps one chain entry to the name Traefik resolves.
func resolveMiddlewareReference(ref string, index map[string]string) string {
	if objectName, ok := index[ref]; ok {
		return objectName
	}
	if sanitised := util.TraefikObjectName(ref); sanitised != "" {
		return sanitised
	}
	return ref
}

// withChainMembers expands a set of middleware ids to include everything the
// chains in it reference, so an assigned chain is served with its members.
//
// Without this a chain reaches Traefik naming middlewares that are nowhere in
// the response, because only the middleware assigned to the resource was
// written out. Cycles terminate: a chain already visited is not expanded twice.
func withChainMembers(records []middlewareRecord, index map[string]string, ids map[string]struct{}) map[string]struct{} {
	byObjectName := make(map[string]middlewareRecord, len(records))
	byID := make(map[string]middlewareRecord, len(records))
	for _, rec := range records {
		byObjectName[rec.ObjectName] = rec
		byID[rec.ID] = rec
	}

	expanded := make(map[string]struct{}, len(ids))
	var visit func(id string)
	visit = func(id string) {
		if _, seen := expanded[id]; seen {
			return
		}
		expanded[id] = struct{}{}

		rec, ok := byID[id]
		if !ok {
			return
		}
		for _, ref := range chainReferences(rec) {
			objectName := resolveMiddlewareReference(ref, index)
			member, ok := byObjectName[objectName]
			if !ok {
				// Another provider's middleware, or one this service does not
				// hold: Traefik resolves it, or reports it unresolved.
				continue
			}
			visit(member.ID)
		}
	}

	for id := range ids {
		visit(id)
	}
	return expanded
}

// middlewareEntryFor returns the configuration to emit for one record, keyed by
// its middleware type as Traefik expects.
func middlewareEntryFor(rec middlewareRecord, index map[string]string) map[string]interface{} {
	config := models.ProcessMiddlewareConfig(rec.Type, resolveChainConfig(rec, index))
	return map[string]interface{}{rec.Type: config}
}
