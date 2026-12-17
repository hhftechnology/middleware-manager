package services

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// Limits on what a request may ask of the CA. Each refusal is an
// ErrRequestRefused, whose text is written for the person who sent it.
const (
	// MinP12PasswordLength is the shortest .p12 password accepted. The
	// bundle is the only copy of the client's private key until it is
	// downloaded, and it is often passed around by mail, so its password
	// is all that stands between a copy of it and the key.
	MinP12PasswordLength = 12
	// MaxClientNameLength caps a client name, which ends up in the
	// certificate's common name and in every generated middleware.
	MaxClientNameLength = 64
	// MaxCAValidityDays caps a certificate authority's life at ten years.
	MaxCAValidityDays = 3650
	// MaxClientValidityDays caps a client certificate's life at three years.
	MaxClientValidityDays = 1095
)

// ErrRequestRefused is returned when a request asks for something the CA
// does not allow. Its text says what to change.
var ErrRequestRefused = errors.New("request refused")

// ErrClientNameTaken is returned when a client certificate with the same name
// already exists.
var ErrClientNameTaken = errors.New("a client certificate with this name already exists")

// requestRefusal is an ErrRequestRefused with the reason for the person.
type requestRefusal struct{ reason string }

func (e *requestRefusal) Error() string { return e.reason }
func (e *requestRefusal) Is(target error) bool {
	return target == ErrRequestRefused
}

func refuse(format string, args ...any) error {
	return &requestRefusal{reason: fmt.Sprintf(format, args...)}
}

// RefusalReason returns the reason a request was refused, written for the
// person who sent it, when err is an ErrRequestRefused.
func RefusalReason(err error) (string, bool) {
	var refusal *requestRefusal
	if errors.As(err, &refusal) {
		return refusal.reason, true
	}
	return "", false
}

// checkCAValidity refuses a CA that would outlive MaxCAValidityDays.
func checkCAValidity(days int) error {
	if days > MaxCAValidityDays {
		return refuse("A certificate authority can be valid for at most %d days (10 years).", MaxCAValidityDays)
	}
	return nil
}

// checkClientRequest refuses a client certificate request whose name,
// password or validity is outside the limits.
func checkClientRequest(req models.CreateClientRequest) error {
	name := req.Name
	if strings.TrimSpace(name) == "" {
		return refuse("The client certificate needs a name.")
	}
	if len(name) > MaxClientNameLength {
		return refuse("A client certificate name can be at most %d characters.", MaxClientNameLength)
	}
	if !clientNameSafe(name) {
		return refuse("A client certificate name can use only letters, digits, dots, dashes, underscores and @.")
	}
	if len([]rune(req.P12Password)) < MinP12PasswordLength {
		return refuse("The .p12 password must be at least %d characters.", MinP12PasswordLength)
	}
	if req.ValidityDays > MaxClientValidityDays {
		return refuse("A client certificate can be valid for at most %d days (3 years).", MaxClientValidityDays)
	}
	return nil
}

// clientNameSafe reports whether every character of name is one an
// identifier may be made of, the same set route parameters allow, so a name
// cannot read as more than one part of a certificate's subject.
func clientNameSafe(name string) bool {
	if name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-', r == '@':
		default:
			return false
		}
	}
	return true
}
