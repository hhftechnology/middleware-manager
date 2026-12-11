package handlers

import (
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// DataSourceHandler handles data source configuration requests
type DataSourceHandler struct {
	ConfigManager *services.ConfigManager
}

// NewDataSourceHandler creates a new data source handler
func NewDataSourceHandler(configManager *services.ConfigManager) *DataSourceHandler {
	return &DataSourceHandler{
		ConfigManager: configManager,
	}
}

// GetDataSources returns all configured data sources
func (h *DataSourceHandler) GetDataSources(c *gin.Context) {
	sources := h.ConfigManager.GetDataSources()
	activeSource := h.ConfigManager.GetActiveSourceName()

	// Format sources to mask passwords
	for key, source := range sources {
		source.FormatBasicAuth()
		sources[key] = source
	}

	c.JSON(http.StatusOK, gin.H{
		"active_source": activeSource,
		"sources":       sources,
	})
}

// GetActiveDataSource returns the active data source configuration
func (h *DataSourceHandler) GetActiveDataSource(c *gin.Context) {
	sourceConfig, err := h.ConfigManager.GetActiveDataSourceConfig()
	if err != nil {
		ResponseWithError(c, http.StatusInternalServerError, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"name":   h.ConfigManager.GetActiveSourceName(),
		"config": sourceConfig,
	})
}

// SetActiveDataSource sets the active data source
func (h *DataSourceHandler) SetActiveDataSource(c *gin.Context) {
	var request struct {
		Name string `json:"name" binding:"required"`
	}

	if err := c.ShouldBindJSON(&request); err != nil {
		ResponseWithError(c, http.StatusBadRequest, "Invalid request: "+err.Error())
		return
	}

	if err := h.ConfigManager.SetActiveDataSource(request.Name); err != nil {
		ResponseWithError(c, http.StatusBadRequest, err.Error())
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
		ResponseWithError(c, http.StatusBadRequest, "Invalid request: "+err.Error())
		return
	}

	if err := h.ConfigManager.UpdateDataSource(name, config); err != nil {
		ResponseWithError(c, http.StatusInternalServerError, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Data source updated successfully",
		"name":    name,
		"config":  config,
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
		if err.Error() == "EOF" {
			// Request body is empty, try to get existing config
			sources := h.ConfigManager.GetDataSources()
			if source, ok := sources[name]; ok {
				config = source
			} else {
				ResponseWithError(c, http.StatusNotFound, fmt.Sprintf("Data source '%s' not found", name))
				return
			}
		} else {
			ResponseWithError(c, http.StatusBadRequest, fmt.Sprintf("Invalid request: %v", err))
			return
		}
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
