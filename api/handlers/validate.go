package handlers

import (
	"net/http"
	"strings"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/models"
)

// maxParamLength caps a path parameter. Nothing this API addresses needs a
// longer identifier: a resource id comes from the upstream, a middleware or
// service id is generated here, and a Traefik object name is bounded by what
// Traefik itself will accept. A cap keeps an arbitrarily long value out of a
// query, a log line and an error message.
const maxParamLength = 128

// validParam returns a path parameter once it is known to be a usable
// identifier, and otherwise answers the request and returns false. A handler
// calls it before the value reaches a query, the filesystem or an upstream
// request, so a value this service will not use never gets that far.
//
// The allowed characters are the ones Traefik accepts in an object name —
// letters, digits, '.', '_', '-' and the '@' that separates a provider suffix.
// Everything else is refused rather than escaped: a path separator, a quote, a
// percent sign or a control character has no meaning in any identifier here,
// and refusing is one rule instead of one rule per destination.
//
// label names the parameter for the person reading the error. It is written
// into the response, so it must be a literal: the value itself never is.
func validParam(w http.ResponseWriter, r *http.Request, param, label string) (string, bool) {
	value := r.PathValue(param)
	switch {
	case value == "":
		apierrors.RespondMessage(w, r, apierrors.CodeInvalidRequest, label+" is required.", nil)
		return "", false
	case len(value) > maxParamLength:
		apierrors.RespondMessage(w, r, apierrors.CodeInvalidRequest, label+" is too long.", nil)
		return "", false
	case !isParamSafe(value):
		apierrors.RespondMessage(w, r, apierrors.CodeInvalidRequest,
			label+" may hold only letters, digits, '.', '_', '-' and '@'.", nil)
		return "", false
	case value == ".", value == "..":
		// Nothing here is named this, and both are path elements that would
		// mean something if a future caller joined an identifier onto a
		// directory. Refusing them keeps that mistake from being reachable.
		apierrors.RespondMessage(w, r, apierrors.CodeInvalidRequest, label+" is not a valid identifier.", nil)
		return "", false
	}
	return value, true
}

// isParamSafe reports whether every character of value is one an identifier
// may be made of.
func isParamSafe(value string) bool {
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-', r == '@':
		default:
			return false
		}
	}
	return true
}

// validDataSourceName returns the data source a request addresses. The set is
// closed: this service knows how to speak to Pangolin and to Traefik, and
// nothing else can be configured, so a name outside the two addresses nothing
// and is refused before it is looked up or written to a configuration file.
func validDataSourceName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("name")
	switch models.DataSourceType(name) {
	case models.PangolinAPI, models.TraefikAPI:
		return name, true
	}
	apierrors.RespondMessage(w, r, apierrors.CodeNotFound,
		"No such data source. This service knows pangolin and traefik.", nil)
	return "", false
}

// validEnumQuery returns a query parameter restricted to a known set. An
// absent parameter takes fallback. A value outside the set is refused: it
// would otherwise reach a WHERE clause, match nothing, and answer an empty
// list, which reads as "there is nothing here" rather than "that filter does
// not exist".
//
// allowed is written by the handler and is listed in the error, so every
// entry must be a literal.
func validEnumQuery(w http.ResponseWriter, r *http.Request, param, fallback string, allowed ...string) (string, bool) {
	value := r.URL.Query().Get(param)
	if value == "" {
		return fallback, true
	}
	for _, candidate := range allowed {
		if value == candidate {
			return value, true
		}
	}
	apierrors.RespondMessage(w, r, apierrors.CodeInvalidRequest,
		"The "+param+" parameter must be one of: "+strings.Join(allowed, ", ")+".", nil)
	return "", false
}
