//go:build !unix

package services

// The supported container deployments use Unix. Other builds reject any
// candidate not identified as a regular file before opening it.
const caReadNonblock = 0
