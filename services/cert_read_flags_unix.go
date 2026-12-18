//go:build unix

package services

import "syscall"

const caReadNonblock = syscall.O_NONBLOCK
