//go:build linux

package fshelper

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceUnixSocketAuthAndSignedOperation(t *testing.T) {
	c, root := testConfig(t)
	c.SocketPath = filepath.Join(root, "fs-helper.sock")
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("helper did not stop")
		}
	}()
	for i := 0; i < 50; i++ {
		if _, err = os.Stat(c.SocketPath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r := testRequest(c, root)
	r, err = Sign(r, []byte(c.SigningKey))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return net.Dial("unix", c.SocketPath) }}
	client := &http.Client{Transport: tr, Timeout: 2 * time.Second}
	resp, err := client.Post("http://fs-helper/v1/filesystem/prepare", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
