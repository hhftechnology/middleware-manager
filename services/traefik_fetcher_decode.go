package services

import (
	"encoding/json"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// decodeHTTPRouters decodes HTTP router response
func (f *TraefikFetcher) decodeHTTPRouters(data []byte) ([]models.TraefikRouter, error) {
	return DecodeArrayOrMap[models.TraefikRouter](data, func(r *models.TraefikRouter, name string) {
		r.Name = name
	})
}

// decodeHTTPServices decodes HTTP service response
func (f *TraefikFetcher) decodeHTTPServices(data []byte) ([]models.TraefikService, error) {
	return DecodeArrayOrMap[models.TraefikService](data, func(s *models.TraefikService, name string) {
		s.Name = name
	})
}

// decodeHTTPMiddlewares decodes HTTP middleware response
func (f *TraefikFetcher) decodeHTTPMiddlewares(data []byte) ([]models.TraefikMiddleware, error) {
	decoded, err := DecodeArrayOrMap[apiMiddlewareShape](data, func(m *apiMiddlewareShape, name string) {
		m.Name = name
	})
	if err != nil {
		return nil, err
	}
	middlewares := make([]models.TraefikMiddleware, 0, len(decoded))
	for _, mw := range decoded {
		out := mw.TraefikMiddleware
		out.IsPlugin = hasPluginSettings(mw.Plugin)
		if mw.Chain != nil {
			out.ChainMembers = append([]string(nil), mw.Chain.Middlewares...)
		}
		middlewares = append(middlewares, out)
	}
	return middlewares, nil
}

// apiMiddlewareShape is a middleware as Traefik's API reports it, with its
// plugin settings left undecoded: only whether there are any is kept. A
// chain's members are kept.
type apiMiddlewareShape struct {
	models.TraefikMiddleware
	Plugin json.RawMessage `json:"plugin,omitempty"`
	// Chain is a chain's settings, which hold only the members' names.
	Chain *struct {
		Middlewares []string `json:"middlewares"`
	} `json:"chain,omitempty"`
}

// hasPluginSettings is whether Traefik reported a plugin object.
func hasPluginSettings(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null" && trimmed != "{}"
}

// decodeTCPRouters decodes TCP router response
func (f *TraefikFetcher) decodeTCPRouters(data []byte) ([]models.TCPRouter, error) {
	return DecodeArrayOrMap[models.TCPRouter](data, func(r *models.TCPRouter, name string) {
		r.Name = name
	})
}

// decodeTCPServices decodes TCP service response
func (f *TraefikFetcher) decodeTCPServices(data []byte) ([]models.TCPService, error) {
	return DecodeArrayOrMap[models.TCPService](data, func(s *models.TCPService, name string) {
		s.Name = name
	})
}

// decodeTCPMiddlewares decodes TCP middleware response
func (f *TraefikFetcher) decodeTCPMiddlewares(data []byte) ([]models.TCPMiddleware, error) {
	return DecodeArrayOrMap[models.TCPMiddleware](data, func(m *models.TCPMiddleware, name string) {
		m.Name = name
	})
}

// decodeUDPRouters decodes UDP router response
func (f *TraefikFetcher) decodeUDPRouters(data []byte) ([]models.UDPRouter, error) {
	return DecodeArrayOrMap[models.UDPRouter](data, func(r *models.UDPRouter, name string) {
		r.Name = name
	})
}

// decodeUDPServices decodes UDP service response
func (f *TraefikFetcher) decodeUDPServices(data []byte) ([]models.UDPService, error) {
	return DecodeArrayOrMap[models.UDPService](data, func(s *models.UDPService, name string) {
		s.Name = name
	})
}

// decodeEntrypoints decodes entrypoints response
func (f *TraefikFetcher) decodeEntrypoints(data []byte) ([]models.TraefikEntrypoint, error) {
	return DecodeArrayOrMap[models.TraefikEntrypoint](data, func(e *models.TraefikEntrypoint, name string) {
		e.Name = name
	})
}
