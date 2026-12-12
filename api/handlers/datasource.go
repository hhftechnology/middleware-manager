package handlers

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
	"github.com/hhftechnology/middleware-manager/util"
)

// DataSourceHandler handles data source configuration requests
type DataSourceHandler struct {
	ConfigManager *services.ConfigManager
	// AllowLocalTargets lets an address point at a loopback, link-local or
	// metadata address. See ServerConfig.AllowLocalDataSources.
	AllowLocalTargets bool
}

// NewDataSourceHandler creates a new data source handler
func NewDataSourceHandler(configManager *services.ConfigManager, allowLocalTargets bool) *DataSourceHandler {
	return &DataSourceHandler{
		ConfigManager:     configManager,
		AllowLocalTargets: allowLocalTargets,
	}
}

// checkTarget validates an address this service has been asked to call.
//
// The reason is logged rather than returned: the caller is unauthenticated, and
// which addresses are refused, or which host failed to resolve, is a map of the
// network this service sits in.
func (h *DataSourceHandler) checkTarget(name, raw string) error {
	if err := util.ValidateOutboundURL(raw, h.AllowLocalTargets); err != nil {
		log.Printf("Refusing data source %q: %v", name, err)
		return err
	}
	return nil
}

// GetDataSources returns all configured data sources
func (h *DataSourceHandler) GetDataSources(c *gin.Context) {
	sources := h.ConfigManager.GetDataSources()
	activeSource := h.ConfigManager.GetActiveSourceName()

	// Secrets are write-only: the response says whether one is stored, never
	// what it is.
	c.JSON(http.StatusOK, gin.H{
		"active_source": activeSource,
		"sources":       models.PublicDataSources(sources),
	})
}

// GetActiveDataSource returns the active data source configuration
func (h *DataSourceHandler) GetActiveDataSource(c *gin.Context) {
	sourceConfig, err := h.ConfigManager.GetActiveDataSourceConfig()
	if err != nil {
		ResponseWithErrorFor(c, http.StatusInternalServerError, "The active data source could not be read.", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"name":   h.ConfigManager.GetActiveSourceName(),
		"config": sourceConfig.Public(),
	})
}

// SetActiveDataSource sets the active data source
func (h *DataSourceHandler) SetActiveDataSource(c *gin.Context) {
	var request struct {
		Name string `json:"name" binding:"required"`
	}

	if err := c.ShouldBindJSON(&request); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	if err := h.ConfigManager.SetActiveDataSource(request.Name); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "That data source cannot be made active.", err)
		return
	}

	// Log the data source change
	log.Printf("Active data source changed to: %s", request.Name)

	c.JSON(http.StatusOK, gin.H{
		"message":        "Data source updated successfully",
		"name":           request.Name,
		"refresh_needed": true,
	})
}

// UpdateDataSource updates a data source configuration
func (h *DataSourceHandler) UpdateDataSource(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		ResponseWithError(c, http.StatusBadRequest, "Data source name is required")
		return
	}

	var config models.DataSourceConfig
	if err := c.ShouldBindJSON(&config); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	if err := h.checkTarget(name, config.URL); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The address is not an acceptable data source URL.", err)
		return
	}

	if err := h.ConfigManager.UpdateDataSource(name, config); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The data source could not be updated.", err)
		return
	}

	// Answer with what is stored, not with what arrived: the request body
	// holds the secrets, and echoing them back would put them in every proxy
	// log and browser cache between here and the client.
	stored, err := h.ConfigManager.GetDataSource(name)
	if err != nil {
		ResponseWithError(c, http.StatusInternalServerError, "Data source saved but could not be read back")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Data source updated successfully",
		"name":    name,
		"config":  stored.Public(),
	})
}

// TestDataSourceConnection tests the connection to a data source
func (h *DataSourceHandler) TestDataSourceConnection(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		ResponseWithError(c, http.StatusBadRequest, "Data source name is required")
		return
	}

	var config models.DataSourceConfig
	if err := c.ShouldBindJSON(&config); err != nil {
		if errors.Is(err, io.EOF) {
			// Request body is empty, try to get existing config
			sources := h.ConfigManager.GetDataSources()
			if source, ok := sources[name]; ok {
				config = source
			} else {
				ResponseWithError(c, http.StatusNotFound, fmt.Sprintf("Data source '%s' not found", name))
				return
			}
		} else {
			ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
			return
		}
	}

	if err := h.checkTarget(name, config.URL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"name":    name,
			"error":   "The address is not an acceptable data source URL.",
		})
		return
	}

	// The config manager owns how a data source is reached, so it owns the
	// connection test too. This handler used to carry its own copy, which had
	// drifted: it probed Traefik at /api/http/routers rather than /api/version
	// and used a fresh http.Client rather than the shared pooled one, so the
	// result of a test did not always match the result of real traffic.
	if err := h.ConfigManager.TestDataSourceConnection(config); err != nil {
		log.Printf("Connection test failed for %s: %v", name, err)
		// The status stays 4xx for clients that read it, and the body carries
		// an explicit success flag so a client can map the outcome from the
		// payload rather than from transport state.
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"name":    name,
			"error":   fmt.Sprintf("Connection test failed: %v", err),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Connection test successful",
		"name":    name,
	})
}
