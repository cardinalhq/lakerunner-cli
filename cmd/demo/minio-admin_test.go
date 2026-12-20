// Copyright 2025-2026 CardinalHQ, Inc
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package demo

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/secure-io/sio-go"
	"golang.org/x/crypto/argon2"
)

func TestEncryptAdminPayloadRoundTrip(t *testing.T) {
	plain := []byte(`notify_webhook:test endpoint="http://example:8080"`)
	enc, err := encryptAdminPayload("secret123", plain)
	if err != nil {
		t.Fatal(err)
	}
	if enc[adminSaltSize] != adminAESGCMID {
		t.Fatalf("algorithm id = %#x", enc[adminSaltSize])
	}
	salt := enc[:adminSaltSize]
	nonce := enc[adminSaltSize+1 : adminSaltSize+1+adminNonceSize]
	stream, err := sio.AES_256_GCM.Stream(argon2.IDKey([]byte("secret123"), salt, 1, 64*1024, 4, 32))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(stream.DecryptReader(bytes.NewReader(enc[adminSaltSize+1+adminNonceSize:]), nonce, nil))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("got %q, want %q", got, plain)
	}
}

func TestMinioAdminRequests(t *testing.T) {
	var gotMethod, gotURL, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotURL, gotAuth = r.Method, r.URL.String(), r.Header.Get("Authorization")
		if r.URL.Path == "/minio/admin/v3/set-config-kv" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("bad config"))
		}
	}))
	defer srv.Close()
	a := newMinioAdmin(strings.TrimPrefix(srv.URL, "http://"), "access", "secret", false)

	if err := a.restart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPost || gotURL != "/minio/admin/v3/service?action=restart" {
		t.Fatalf("restart sent %s %s", gotMethod, gotURL)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=access/") {
		t.Fatalf("unsigned request: %q", gotAuth)
	}

	err := a.setConfigKV(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "bad config") {
		t.Fatalf("expected server error, got %v", err)
	}
	if gotMethod != http.MethodPut {
		t.Fatalf("set-config-kv sent %s", gotMethod)
	}
}
