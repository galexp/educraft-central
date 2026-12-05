// cert-helper is an isolated staging-only receiver for signed certificate requests.
// It must never be exposed on TCP or configured with the live certificate root.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/certhelper"
)

func requireDirectory(path string, private bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) == "/" {
		return errors.New("absolute non-root directory required")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("directory missing or unsafe")
	}
	if private && info.Mode().Perm()&0077 != 0 {
		return errors.New("private directory permissions required")
	}
	return nil
}

func configuration() (certhelper.Receiver, string, error) {
	var receiver certhelper.Receiver
	socket := strings.TrimSpace(os.Getenv("CERT_HELPER_SOCKET"))
	if !filepath.IsAbs(socket) || filepath.Clean(socket) == "/" {
		return receiver, "", errors.New("absolute socket path required")
	}
	if err := requireDirectory(filepath.Dir(socket), true); err != nil {
		return receiver, "", fmt.Errorf("socket directory: %w", err)
	}
	if _, err := os.Lstat(socket); err == nil {
		return receiver, "", errors.New("socket path already exists; refusing to replace")
	} else if !os.IsNotExist(err) {
		return receiver, "", err
	}
	key := os.Getenv("CERT_HELPER_SIGNING_KEY")
	if len(key) < 32 {
		return receiver, "", errors.New("dedicated signing key must be at least 32 bytes")
	}
	if os.Getenv("CERT_HELPER_STAGING") != "true" {
		return receiver, "", errors.New("staging-only helper requires CERT_HELPER_STAGING=true")
	}
	certRoot := os.Getenv("CERT_HELPER_CERT_ROOT")
	challengeRoot := os.Getenv("CERT_HELPER_CHALLENGE_ROOT")
	replayDir := os.Getenv("CERT_HELPER_REPLAY_DIR")
	if err := requireDirectory(certRoot, false); err != nil {
		return receiver, "", fmt.Errorf("certificate root: %w", err)
	}
	if !strings.Contains(filepath.Base(filepath.Clean(certRoot)), "staging") {
		return receiver, "", errors.New("certificate root must be staging-specific")
	}
	if err := requireDirectory(challengeRoot, false); err != nil {
		return receiver, "", fmt.Errorf("challenge root: %w", err)
	}
	if filepath.Clean(certRoot) == filepath.Clean(challengeRoot) {
		return receiver, "", errors.New("certificate and challenge roots must differ")
	}
	if err := requireDirectory(replayDir, true); err != nil {
		return receiver, "", fmt.Errorf("replay directory: %w", err)
	}
	domains := map[string]bool{}
	for _, d := range strings.Split(os.Getenv("CERT_HELPER_ALLOWED_DOMAINS"), ",") {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if !strings.HasSuffix(d, ".educraft360.com") || strings.Count(d, ".") != 2 {
			return receiver, "", errors.New("invalid authorised school domain")
		}
		domains[d] = true
	}
	if len(domains) == 0 {
		return receiver, "", errors.New("explicit authorised school domains required")
	}
	issuer := certhelper.Issuer(certhelper.Service{Config: certhelper.Config{
		CertbotImage: "certbot/certbot:v5.10.0", CertRoot: certRoot,
		ChallengeRoot: challengeRoot, AllowedDomains: domains, Staging: true,
	}})
	// The helper refuses issuance unless the Linux challenge adapter is
	// explicitly configured. This avoids invoking Certbot with no HTTP route.
	nginxDir := strings.TrimSpace(os.Getenv("CERT_HELPER_NGINX_SCHOOL_DIR"))
	if nginxDir != "" {
		if err := requireDirectory(nginxDir, false); err != nil {
			return receiver, "", fmt.Errorf("nginx school directory: %w", err)
		}
		issuer = certhelper.Lifecycle{
			Config:    certhelper.Config{CertbotImage: "certbot/certbot:v5.10.0", CertRoot: certRoot, ChallengeRoot: challengeRoot, AllowedDomains: domains, Staging: true},
			Challenge: certhelper.NginxChallengeAdapter{SchoolConfigDir: nginxDir, AllowedDomains: domains},
			Issuer:    issuer,
			Verifier:  certhelper.StagingMaterialVerifier{},
		}
	} else {
		return receiver, "", errors.New("CERT_HELPER_NGINX_SCHOOL_DIR is required for safe challenge activation")
	}
	receiver = certhelper.Receiver{
		SigningKey: []byte(key), AllowedDomains: domains,
		Replay: certhelper.ReplayStore{Directory: replayDir},
		Issuer: issuer, Now: time.Now,
	}
	return receiver, socket, receiver.VerifyReceiverConfig()
}

func main() {
	receiver, socket, err := configuration()
	if err != nil {
		log.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = listener.Close(); _ = os.Remove(socket) }()
	gid, err := strconv.Atoi(os.Getenv("CERT_HELPER_CLIENT_GID"))
	if err != nil || gid <= 0 {
		log.Fatal("CERT_HELPER_CLIENT_GID must be a positive numeric GID")
	}
	if err := os.Chown(socket, os.Getuid(), gid); err != nil {
		log.Fatal(err)
	}
	if err := os.Chmod(socket, 0660); err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Handler: receiver.Handler(), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Printf("staging certificate helper listening on Unix socket")
	if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
