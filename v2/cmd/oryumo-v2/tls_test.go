package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// managementCertificate 只在临时目录生成验证证书，绝不读取或覆盖现场证书。
func managementCertificate(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	privateKey, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	directory := t.TempDir()
	certFile, keyFile := filepath.Join(directory, "fullchain.pem"), filepath.Join(directory, "privkey.pem")
	if err = os.WriteFile(certFile, certificate, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey}), 0600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		t.Fatal("临时证书无法加载")
	}
	return certFile, keyFile, roots
}

// TestManagementTLS 验证独立管理入口的证书校验、实际 HTTPS 请求及最低 TLS 版本。
func TestManagementTLS(t *testing.T) {
	certFile, keyFile, roots := managementCertificate(t)
	for _, pair := range [][3]string{{certFile, "", "https://localhost"}, {"", keyFile, "https://localhost"}, {certFile, keyFile, "http://localhost"}, {"missing.pem", keyFile, "https://localhost"}} {
		if _, err := loadManagementTLS(pair[0], pair[1], pair[2]); err == nil {
			t.Fatal("无效 HTTPS 配置未被拒绝")
		}
	}
	if configuration, err := loadManagementTLS("", "", "https://localhost"); err != nil || configuration != nil {
		t.Fatal("现有 HTTPS 反向代理模式应保持可用")
	}
	configuration, err := loadManagementTLS(certFile, keyFile, "https://localhost:28090")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	server.TLS = configuration
	server.StartTLS()
	defer server.Close()
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent || response.TLS.Version != tls.VersionTLS13 {
		t.Fatal("独立 HTTPS 入口未按预期运行")
	}
	oldClient := &tls.Config{RootCAs: roots, MaxVersion: tls.VersionTLS12}
	connection, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", server.Listener.Addr().String(), oldClient)
	if err == nil {
		connection.Close()
		t.Fatal("独立管理入口错误地接受了旧 TLS 版本")
	}
}
