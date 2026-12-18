package services

import "github.com/hhftechnology/middleware-manager/models"

// GenerateCA makes a CA in basePath, whatever folder is set, so tests can
// place one without setting the folder first. The service itself uses
// CreateCA, which takes the folder set when the CA is saved.
func (cg *CertGenerator) GenerateCA(req models.CreateCARequest, basePath string) (*models.MTLSConfig, error) {
	basePath, err := cg.certsDir(basePath)
	if err != nil {
		return nil, err
	}
	return cg.generateCA(req, basePath, true)
}
