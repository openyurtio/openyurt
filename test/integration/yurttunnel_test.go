/*
Copyright 2020 The OpenYurt Authors.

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

package integration

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/cert"
	"k8s.io/klog/v2"
	anpserver "sigs.k8s.io/apiserver-network-proxy/pkg/server"

	"github.com/openyurtio/openyurt/pkg/yurtmanager/webhook/util/generator"
	ta "github.com/openyurtio/openyurt/pkg/yurttunnel/agent"
	hw "github.com/openyurtio/openyurt/pkg/yurttunnel/handlerwrapper"
	tr "github.com/openyurtio/openyurt/pkg/yurttunnel/handlerwrapper/tracerequest"
	ts "github.com/openyurtio/openyurt/pkg/yurttunnel/server"
)

const (
	DummyServerPort          = 9515
	ServerMasterPort         = 9516
	ServerMasterInsecurePort = 9517
	ServerAgentPort          = 9518
	HTTPPath                 = "yurttunel-test"
	DummyServerResponse      = "dummy server"
	InterceptorServerUDSFile = "interceptor-proxier.sock"
)

// Each run needs a fresh certificate for both ends of the tunnel.
func newTunnelTLS(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	caKey, err := generator.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	ca, err := cert.NewSelfSignedCACert(cert.Config{CommonName: "yurttunnel-test-ca"}, caKey)
	if err != nil {
		t.Fatal(err)
	}
	key, err := generator.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := generator.NewSignedCert(cert.Config{
		CommonName: "localhost",
		AltNames:   cert.AltNames{IPs: []net.IP{net.ParseIP("127.0.0.1")}},
		Usages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}, key, ca, caKey)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca)
	pair := []tls.Certificate{{Certificate: [][]byte{leaf.Raw}, PrivateKey: key}}
	server := &tls.Config{Certificates: pair, ClientCAs: roots}
	client := &tls.Config{Certificates: pair, RootCAs: roots, ServerName: "127.0.0.1"}
	return server, client
}

func startDummyServer(t *testing.T, tlsCfg *tls.Config) {
	m := http.NewServeMux()
	m.HandleFunc("/"+HTTPPath, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		n, err := w.Write([]byte(DummyServerResponse))
		if err != nil {
			t.Errorf("fail to write response: %v", err)
		}
		if n != len([]byte(DummyServerResponse)) {
			t.Errorf("fail to write response: write %d of the %d bytes",
				n, len([]byte(DummyServerResponse)))
		}
	})

	s := &http.Server{
		TLSConfig: tlsCfg,
		Addr:      fmt.Sprintf("127.0.0.1:%d", DummyServerPort),
		Handler:   m,
	}

	klog.Infof("[TEST] dummy-server is listening on :%d", DummyServerPort)
	if err := s.ListenAndServeTLS("", ""); err != nil {
		t.Errorf("the dummy-server failed: %v", err)
	}
}

func startDummyClient(t *testing.T, wg *sync.WaitGroup, tlsCfg *tls.Config) {
	defer wg.Done()
	c := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: tlsCfg,
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.Dial("tcp", "127.0.0.1:9516")
			},
		},
	}

	r, err := http.NewRequest(http.MethodGet, "https://127.0.0.1:9515/"+HTTPPath, nil)
	if err != nil {
		t.Errorf("fail to generate http request: %v", err)
	}

	rep, err := c.Do(r)
	if err != nil {
		t.Errorf("fail to send request to the server: %v", err)
		return
	}
	if rep.StatusCode != http.StatusOK {
		t.Errorf("the response status code is incorrect, expect: %d, get: %d",
			http.StatusOK, rep.StatusCode)
	}
	defer rep.Body.Close()
	content, err := io.ReadAll(rep.Body)
	if err != nil {
		t.Errorf("fail to read from the response body: %v", err)
	}
	if string(content) != DummyServerResponse {
		t.Errorf("fail to read from the response body: expect %s, get %s",
			DummyServerResponse, string(content))
	}

	klog.Info("[TEST] successfully send request to the Dummy server")
}

func startTunnelServer(tlsCfg *tls.Config) {
	wrappers := hw.HandlerWrappers([]hw.Middleware{
		tr.NewTraceReqMiddleware(),
	})

	_, err := os.Stat(InterceptorServerUDSFile)
	if !os.IsNotExist(err) {
		os.Remove(InterceptorServerUDSFile)
	}

	tunnelServer := ts.NewTunnelServer(
		false,                    /*egressSelectorEnabled*/
		InterceptorServerUDSFile, /* interceptorServerUDSFile*/
		fmt.Sprintf("127.0.0.1:%d", ServerMasterPort),         /* serverMasterAddr */
		fmt.Sprintf("127.0.0.1:%d", ServerMasterInsecurePort), /* serverMasterInsecureAddr */
		fmt.Sprintf("127.0.0.1:%d", ServerAgentPort),          /* serverAgentAddr */
		1,      /* serverCount */
		tlsCfg, /* tlsCfg */
		tlsCfg,
		wrappers,                                /* hw.HandlerWrappers */
		string(anpserver.ProxyStrategyDestHost), /* proxyStrategy */
	)
	tunnelServer.Run()
	klog.Info("[TEST] Yurttunnel Server is running")
}

func startTunnelAgent(tlsCfg *tls.Config) {
	tunnelAgent := ta.NewTunnelAgent(
		tlsCfg, /* tlsCfg */
		fmt.Sprintf("127.0.0.1:%d", ServerAgentPort), /* tunnelServerAddr */
		"dummy-agent",                   /* nodeName */
		"ipv4=127.0.0.1&host=localhost", /* agentIdentifiers */
	)
	tunnelAgent.Run(wait.NeverStop)
	klog.Info("[TEST] Yurttunnel Agent is running")
}

func TestYurttunnel(t *testing.T) {
	defer func() {
		_, err := os.Stat(InterceptorServerUDSFile)
		if !os.IsNotExist(err) {
			os.Remove(InterceptorServerUDSFile)
		}
	}()
	serverTLS, clientTLS := newTunnelTLS(t)
	var wg sync.WaitGroup
	// 1. start a dummy server
	go startDummyServer(t, serverTLS.Clone())

	// 2. setup a tunnel server
	go startTunnelServer(serverTLS)
	time.Sleep(1 * time.Second)

	// // 3. setup a tunnel agent
	go startTunnelAgent(clientTLS.Clone())
	time.Sleep(1 * time.Second)

	// 4. create a dummy client and send requests to the tunnel server
	wg.Add(1)
	go startDummyClient(t, &wg, clientTLS)
	wg.Wait()
}
