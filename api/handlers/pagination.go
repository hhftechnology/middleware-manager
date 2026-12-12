package handlers

import (
	"strconv"

	"github.com/gin-gonic/gin"
	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// PaginationParams holds pagination parameters
type PaginationParams struct {
	Page     int
	PageSize int
	Offset   int
}

// PaginatedResponse represents a paginated API response
type PaginatedResponse struct {
	Data       interface{} `json:"data"`
	Total      int         `json:"total"`
	Page       int         `json:"page"`
	PageSize   int         `json:"page_size"`
	TotalPages int         `json:"total_pages"`
}

// DefaultPageSize is the default number of items per page
const DefaultPageSize = 50

// MaxPageSize is the maximum number of items per page
const MaxPageSize = 100

// GetPaginationParams returns the page the request asks for. A parameter this
// service cannot read is refused rather than ignored: silently serving page 1
// for ?page=abc, or 100 rows for ?page_size=5000, hides a client's bug and
// makes two different requests look like the same one in the log. When it
// returns false it has already answered the request.
func GetPaginationParams(c *gin.Context) (PaginationParams, bool) {
	page := 1
	if raw := c.Query("page"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			apierrors.RespondMessage(c, apierrors.CodeInvalidRequest,
				"The page parameter must be a whole number of 1 or more.", err)
			return PaginationParams{}, false
		}
		page = value
	}

	pageSize := DefaultPageSize
	if raw := c.Query("page_size"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			apierrors.RespondMessage(c, apierrors.CodeInvalidRequest,
				"The page_size parameter must be a whole number of 1 or more.", err)
			return PaginationParams{}, false
		}
		if value > MaxPageSize {
			apierrors.RespondMessage(c, apierrors.CodeInvalidRequest,
				"The page_size parameter must not exceed "+strconv.Itoa(MaxPageSize)+".", nil)
			return PaginationParams{}, false
		}
		pageSize = value
	}

	return PaginationParams{
		Page:     page,
		PageSize: pageSize,
		Offset:   (page - 1) * pageSize,
	}, true
}

// NewPaginatedResponse creates a new paginated response
func NewPaginatedResponse(data interface{}, total int, params PaginationParams) PaginatedResponse {
	totalPages := total / params.PageSize
	if total%params.PageSize > 0 {
		totalPages++
	}

	return PaginatedResponse{
		Data:       data,
		Total:      total,
		Page:       params.Page,
		PageSize:   params.PageSize,
		TotalPages: totalPages,
	}
}

// IsPaginationRequested checks if pagination is requested
func IsPaginationRequested(c *gin.Context) bool {
	return c.Query("page") != "" || c.Query("page_size") != ""
}
