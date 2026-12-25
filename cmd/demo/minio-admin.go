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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7/pkg/signer"
	"github.com/secure-io/sio-go"
	"golang.org/x/crypto/argon2"
)

// minioAdmin is a minimal client for the two MinIO admin API calls that
// minio-setup needs: setting a config key/value and restarting the server.
type minioAdmin struct {
	endpoint  string
	accessKey string
	secretKey string
	secure    bool
	client    *http.Client
}

func newMinioAdmin(endpoint, accessKey, secretKey string, secure bool) *minioAdmin {
	return &minioAdmin{
		endpoint:  endpoint,
		accessKey: accessKey,
		secretKey: secretKey,
		secure:    secure,
		client:    &http.Client{},
	}
}

// setConfigKV applies a config line such as `notify_webhook:test endpoint="..."`.
// The admin API requires the body encrypted with the caller's secret key.
func (a *minioAdmin) setConfigKV(ctx context.Context, kv string) error {
	body, err := encryptAdminPayload(a.secretKey, []byte(kv))
	if err != nil {
		return fmt.Errorf("encrypt config: %w", err)
	}
	return a.do(ctx, http.MethodPut, "/set-config-kv", nil, body)
}

// restart asks the server to restart so new notification targets load.
func (a *minioAdmin) restart(ctx context.Context) error {
	return a.do(ctx, http.MethodPost, "/service", url.Values{"action": {"restart"}}, nil)
}

func (a *minioAdmin) do(ctx context.Context, method, path string, query url.Values, body []byte) error {
	scheme := "http"
	if a.secure {
		scheme = "https"
	}
	u := url.URL{
		Scheme:   scheme,
		Host:     a.endpoint,
		Path:     "/minio/admin/v3" + path,
		RawQuery: query.Encode(),
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
	req = signer.SignV4(*req, a.accessKey, a.secretKey, "", "us-east-1")

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%s %s: %s: %s", method, u.Path, resp.Status, strings.TrimSpace(string(msg)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// Admin payload encryption, as the MinIO server expects it:
// salt(32) | algorithm id(1) | nonce(8) | sio AES-256-GCM stream,
// keyed by Argon2id(secretKey, salt).
const (
	adminSaltSize  = 32
	adminNonceSize = 8
	adminAESGCMID  = 0x00
)

func encryptAdminPayload(secretKey string, data []byte) ([]byte, error) {
	header := make([]byte, adminSaltSize+1+adminNonceSize)
	if _, err := rand.Read(header); err != nil {
		return nil, err
	}
	salt := header[:adminSaltSize]
	header[adminSaltSize] = adminAESGCMID
	nonce := header[adminSaltSize+1:]

	key := argon2.IDKey([]byte(secretKey), salt, 1, 64*1024, 4, 32)
	stream, err := sio.AES_256_GCM.Stream(key)
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	out.Write(header)
	w := stream.EncryptWriter(&out, nonce, nil)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
