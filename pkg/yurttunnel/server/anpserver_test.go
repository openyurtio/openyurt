/*
Copyright 2025 The OpenYurt Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"testing"
	"time"
)

// tunnelPKI holds a CA together with the server and client certificates used by
// the agent server handshake test.
type tunnelPKI struct {
	pool   *x509.CertPool
	server tls.Certificate
	client tls.Certificate
}

func newTunnelPKI(t *testing.T) *tunnelPKI {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("could not generate ca key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "openyurt-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("could not create ca certificate: %v", err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("could not parse ca certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)

	issue := func(serial int64, cn string, usages []x509.ExtKeyUsage, dnsNames []string) tls.Certificate {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatalf("could not generate key for %s: %v", cn, err)
		}
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn, Organization: []string{"openyurt:yurttunnel"}},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  usages,
			DNSNames:     dnsNames,
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
		if err != nil {
			t.Fatalf("could not create certificate for %s: %v", cn, err)
		}
		leaf, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatalf("could not parse certificate for %s: %v", cn, err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	}

	return &tunnelPKI{
		pool:   pool,
		server: issue(2, "tunnel-server", []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, []string{"tunnel-server"}),
		client: issue(3, "tunnel-agent-client", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, nil),
	}
}

// serverTLSConfig builds the same tls configuration that
// certmanager.GenTLSConfigUseCurrentCertAndCertPool produces in "server" mode
// and that yurt-tunnel-server shares between its listeners.
func (p *tunnelPKI) serverTLSConfig() *tls.Config {
	cert := p.server
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ClientCAs:  p.pool,
		ClientAuth: tls.VerifyClientCertIfGiven,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return &cert, nil
		},
	}
}

// handshake performs a tls handshake over an in memory connection and returns
// the error seen by the server side.
func handshake(serverCfg, clientCfg *tls.Config) error {
	serverConn, clientConn := net.Pipe()
	deadline := time.Now().Add(30 * time.Second)
	_ = serverConn.SetDeadline(deadline)
	_ = clientConn.SetDeadline(deadline)

	serverErr := make(chan error, 1)
	go func() {
		server := tls.Server(serverConn, serverCfg)
		serverErr <- server.Handshake()
		server.Close()
	}()

	go func() {
		client := tls.Client(clientConn, clientCfg)
		_ = client.Handshake()
		client.Close()
	}()

	select {
	case err := <-serverErr:
		return err
	case <-time.After(60 * time.Second):
		return errors.New("timeout waiting for the server handshake")
	}
}

func TestAgentServerTLSConfig(t *testing.T) {
	pki := newTunnelPKI(t)
	shared := pki.serverTLSConfig()
	agentCfg := agentServerTLSConfig(shared)

	if agentCfg.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Errorf("expect ClientAuth %v for the agent server, got %v", tls.RequireAndVerifyClientCert, agentCfg.ClientAuth)
	}
	if shared.ClientAuth != tls.VerifyClientCertIfGiven {
		t.Errorf("the shared server configuration must not be modified, got ClientAuth %v", shared.ClientAuth)
	}

	testcases := map[string]struct {
		clientCerts []tls.Certificate
		expectErr   bool
	}{
		"agent without a client certificate is rejected": {
			clientCerts: nil,
			expectErr:   true,
		},
		"agent with a certificate signed by the cluster ca is accepted": {
			clientCerts: []tls.Certificate{pki.client},
			expectErr:   false,
		},
	}

	for name, tc := range testcases {
		t.Run(name, func(t *testing.T) {
			err := handshake(agentCfg, &tls.Config{
				MinVersion:   tls.VersionTLS12,
				RootCAs:      pki.pool,
				ServerName:   "tunnel-server",
				Certificates: tc.clientCerts,
			})
			if tc.expectErr && err == nil {
				t.Error("expect the agent server handshake to fail, but it succeeded")
			}
			if !tc.expectErr && err != nil {
				t.Errorf("expect the agent server handshake to succeed, got %v", err)
			}
		})
	}
}
