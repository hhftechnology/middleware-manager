package services

import (
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// The mTLS warnings the status endpoint reports.
const (
	warnMTLSCAExpiring     = "mtls_ca_expiring"
	warnMTLSClientExpiring = "mtls_client_expiring"
	warnMTLSOverlapEnding  = "mtls_ca_overlap_ending"
)

// mtlsExpiryWindow is how far ahead an expiry is warned about.
const mtlsExpiryWindow = 30 * 24 * time.Hour

// mtlsWarnNames is how many client names one warning lists.
const mtlsWarnNames = 5

// addMTLSWarnings warns, while mutual TLS is in use, about a CA or client
// certificates that expire within mtlsExpiryWindow, and about a rollover's
// overlap that ends while clients still use the replaced CA. A failed read
// is logged and gives no warning: these are reminders, and the merge must
// not stop for them.
func (cp *ConfigProxy) addMTLSWarnings(state *mergeState, now time.Time) {
	ca, err := loadCAState(cp.db)
	if err != nil || ca.issuerPEM == "" {
		if err != nil {
			slog.Debug("the mTLS expiry check could not read the CA", "error", err)
		}
		return
	}

	// The root and the issuing CA; a client certificate stops working when
	// either of them expires.
	var earliest time.Time
	var which string
	for _, entry := range []struct{ pem, name string }{{ca.rootPEM, "root"}, {ca.issuerPEM, "issuing"}} {
		if entry.pem == "" {
			continue
		}
		cert, err := parseCertPEM(entry.pem)
		if err != nil {
			continue
		}
		if earliest.IsZero() || cert.NotAfter.Before(earliest) {
			earliest, which = cert.NotAfter, entry.name
		}
	}
	if !earliest.IsZero() && earliest.Sub(now) < mtlsExpiryWindow {
		state.warn(ProxyWarning{
			Code:    warnMTLSCAExpiring,
			Message: caExpiryMessage(which, earliest, now),
		})
	}

	if ca.overlapActive(now) && ca.prevUntil.Time.Sub(now) < 7*24*time.Hour {
		if names := cp.clientsOn(ca, now, CAStatusPrevious); len(names) > 0 {
			state.warn(ProxyWarning{
				Code: warnMTLSOverlapEnding,
				Message: fmt.Sprintf("The previous mTLS certificate authority stops being trusted on %s, and %s still on it. Issue them new certificates before then.",
					ca.prevUntil.Time.Format("2 Jan 2006"), clientList(names)),
			})
		}
	}

	rows, err := cp.db.Query(`SELECT name, expiry FROM mtls_clients WHERE revoked = 0 AND expiry IS NOT NULL AND expiry < ? ORDER BY expiry, name`, now.Add(mtlsExpiryWindow))
	if err != nil {
		slog.Debug("the mTLS expiry check could not read the clients", "error", err)
		return
	}
	defer rows.Close()
	var expiring, expired []string
	for rows.Next() {
		var name string
		var expiry time.Time
		if err := rows.Scan(&name, &expiry); err != nil {
			return
		}
		if expiry.Before(now) {
			expired = append(expired, name)
		} else {
			expiring = append(expiring, name)
		}
	}
	if err := rows.Err(); err != nil {
		slog.Debug("the mTLS expiry check could not read the clients", "error", err)
		return
	}
	if len(expiring) > 0 {
		state.warn(ProxyWarning{
			Code:    warnMTLSClientExpiring,
			Message: fmt.Sprintf("Within 30 days, %s. Issue new certificates to keep those devices working.", expiryClause(expiring)),
		})
	}
	if len(expired) > 0 {
		state.warn(ProxyWarning{
			Code:    warnMTLSClientExpiring,
			Message: fmt.Sprintf("The client certificates of %s have expired, so Traefik refuses them. Issue new ones, or delete these.", nameList(expired)),
		})
	}
}

func caExpiryMessage(which string, expiry, now time.Time) string {
	if expiry.Before(now) {
		return fmt.Sprintf("The mTLS %s certificate authority expired on %s, so Traefik refuses every client certificate it signed. Roll it over to a new one in the mTLS settings.", which, expiry.Format("2 Jan 2006"))
	}
	return fmt.Sprintf("The mTLS %s certificate authority expires on %s, and every client certificate it signed stops working then. Roll it over to a new one in the mTLS settings before that.", which, expiry.Format("2 Jan 2006"))
}

// clientsOn names the unrevoked clients whose certificate the given CA signed.
func (cp *ConfigProxy) clientsOn(ca *caState, now time.Time, status string) []string {
	rows, err := cp.db.Query(`SELECT name, cert FROM mtls_clients WHERE revoked = 0 AND (expiry IS NULL OR expiry > ?) ORDER BY name`, now)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name, cert string
		if err := rows.Scan(&name, &cert); err != nil {
			return names
		}
		if ca.clientCAStatus(cert, now) == status {
			names = append(names, name)
		}
	}
	if err := rows.Err(); err != nil {
		slog.Debug("the mTLS overlap check could not read every client", "error", err)
	}
	return names
}

func expiryClause(names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf("the client certificate of %s expires", nameList(names))
	}
	return fmt.Sprintf("the client certificates of %s expire", nameList(names))
}

func clientList(names []string) string {
	if len(names) == 1 {
		return nameList(names) + " is"
	}
	return nameList(names) + " are"
}

// nameList joins names for a sentence, listing a few and counting the rest.
func nameList(names []string) string {
	shown := names
	rest := 0
	if len(shown) > mtlsWarnNames {
		shown, rest = names[:mtlsWarnNames], len(names)-mtlsWarnNames
	}
	quoted := make([]string, len(shown))
	for i, n := range shown {
		quoted[i] = fmt.Sprintf("%q", n)
	}
	switch {
	case rest > 0:
		return fmt.Sprintf("%s and %d more", strings.Join(quoted, ", "), rest)
	case len(quoted) == 1:
		return quoted[0]
	default:
		return strings.Join(quoted[:len(quoted)-1], ", ") + " and " + quoted[len(quoted)-1]
	}
}
