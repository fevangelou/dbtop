package mssql

import (
	"testing"

	"github.com/microsoft/go-mssqldb/msdsn"

	"github.com/fevangelou/dbtop/internal/config"
)

// Checks what the driver will really do, not just the URL we build.
func TestConnURLCertificateChecks(t *testing.T) {
	cases := []struct {
		name      string
		host      string
		trustCert bool
		wantTrust bool
		wantEnc   bool
	}{
		{"remote verifies", "db.example.com", false, false, true},
		{"remote with --trust-cert", "db.example.com", true, true, true},
		{"remote IP verifies", "10.0.0.5", false, false, true},
		{"looks like localhost", "localhost.example.com", false, false, true},
		{"localhost", "localhost", false, true, false},
		{"IPv4 loopback", "127.0.0.1", false, true, false},
		{"IPv6 loopback", "::1", false, true, false},
		{"default host", "", false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := msdsn.Parse(connURL(config.Config{Host: tc.host, TrustCert: tc.trustCert, Password: "p@ss:/?#", HasPassword: true}))
			if err != nil {
				t.Fatal(err)
			}
			if got.TrustServerCertificate != tc.wantTrust || got.TLSConfig.InsecureSkipVerify != tc.wantTrust {
				t.Errorf("trust = %v, skipVerify = %v, want %v", got.TrustServerCertificate, got.TLSConfig.InsecureSkipVerify, tc.wantTrust)
			}
			if enc := got.Encryption == msdsn.EncryptionRequired; enc != tc.wantEnc {
				t.Errorf("encryption required = %v, want %v", enc, tc.wantEnc)
			}
			if got.Port != 1433 || got.User != "sa" || got.Password != "p@ss:/?#" {
				t.Errorf("unexpected connection details: port=%d user=%q", got.Port, got.User)
			}
		})
	}
}
