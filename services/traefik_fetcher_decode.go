package services

import (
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
	return DecodeArrayOrMap[models.TraefikMiddleware](data, func(m *models.TraefikMiddleware, name string) {
		m.Name = name
	})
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
