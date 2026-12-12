package models

import (
	"testing"
)

func TestTCPRouter_ScanValue(t *testing.T) {
	original := TCPRouter{Name: "tcp-router", Rule: "HostSNI(`*`)"}

	data, err := original.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}

	var scanned TCPRouter
	if err := scanned.Scan(data); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if scanned.Name != "tcp-router" {
		t.Errorf("Name = %q, want tcp-router", scanned.Name)
	}

	t.Run("nil", func(t *testing.T) {
		var r TCPRouter
		if err := r.Scan(nil); err != nil {
			t.Errorf("Scan(nil) error = %v", err)
		}
	})
}

func TestUDPRouter_ScanValue(t *testing.T) {
	original := UDPRouter{Name: "udp-router"}

	data, err := original.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}

	var scanned UDPRouter
	if err := scanned.Scan(data); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if scanned.Name != "udp-router" {
		t.Errorf("Name = %q, want udp-router", scanned.Name)
	}

	t.Run("nil", func(t *testing.T) {
		var r UDPRouter
		if err := r.Scan(nil); err != nil {
			t.Errorf("Scan(nil) error = %v", err)
		}
	})
}

func TestTCPService_ScanValue(t *testing.T) {
	original := TCPService{Name: "tcp-svc"}

	data, err := original.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}

	var scanned TCPService
	if err := scanned.Scan(data); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if scanned.Name != "tcp-svc" {
		t.Errorf("Name = %q, want tcp-svc", scanned.Name)
	}
}

func TestUDPService_ScanValue(t *testing.T) {
	original := UDPService{Name: "udp-svc"}

	data, err := original.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}

	var scanned UDPService
	if err := scanned.Scan(data); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if scanned.Name != "udp-svc" {
		t.Errorf("Name = %q, want udp-svc", scanned.Name)
	}
}

func TestTCPMiddleware_ScanValue(t *testing.T) {
	original := TCPMiddleware{Name: "tcp-mw", Type: "inFlightConn"}

	data, err := original.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}

	var scanned TCPMiddleware
	if err := scanned.Scan(data); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if scanned.Name != "tcp-mw" {
		t.Errorf("Name = %q, want tcp-mw", scanned.Name)
	}

	t.Run("nil", func(t *testing.T) {
		var m TCPMiddleware
		if err := m.Scan(nil); err != nil {
			t.Errorf("Scan(nil) error = %v", err)
		}
	})
}
