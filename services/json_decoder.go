package services

import (
	"encoding/json"
	"fmt"
	"sort"
)

// DecodeArrayOrMap decodes JSON data that can be either an array or a map
// This is a common pattern in Traefik API responses where the same endpoint
// can return data in different formats depending on the provider
//
// Type parameters:
// - T: The type of items in the array/map values
//
// Returns a slice of items with their names populated from map keys if applicable
func DecodeArrayOrMap[T any](data []byte, setName func(*T, string)) ([]T, error) {
	// Try array first (more common in newer Traefik versions)
	var items []T
	if err := json.Unmarshal(data, &items); err == nil {
		return items, nil
	}

	// Try map format (common in older versions or certain providers)
	var itemsMap map[string]T
	if err := json.Unmarshal(data, &itemsMap); err != nil {
		return nil, fmt.Errorf("failed to parse as array or map: %w", err)
	}

	// Convert map to slice, setting names from keys. The keys are taken in
	// order so the same response always yields the same slice.
	names := make([]string, 0, len(itemsMap))
	for name := range itemsMap {
		names = append(names, name)
	}
	sort.Strings(names)
	items = make([]T, 0, len(itemsMap))
	for _, name := range names {
		item := itemsMap[name]
		setName(&item, name)
		items = append(items, item)
	}

	return items, nil
}
