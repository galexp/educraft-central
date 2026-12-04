package certhelper

import (
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "time"
)

// ReplayStore atomically records authorization nonces on the local filesystem.
// It is intended for a single privileged helper host with a private directory.
// Keep nonce records for at least the maximum authorization lifetime; cleanup
// must only remove entries older than that window.
type ReplayStore struct { Directory string }

// Consume verifies the signed request before atomically claiming its nonce.
// A successful call permits exactly one attempt, including when the operation
// subsequently fails. The helper must independently derive its domain allowlist.
func (s ReplayStore) Consume(a Authorization, key []byte, now time.Time, allowed map[string]bool) error {
 if err := VerifyAuthorization(a, key, now, allowed); err != nil { return err }
 if !filepath.IsAbs(s.Directory) || filepath.Clean(s.Directory) == string(filepath.Separator) { return errors.New("invalid replay directory") }
 info, err := os.Lstat(s.Directory)
 if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 { return errors.New("replay directory must be a private real directory") }
 sum := sha256.Sum256([]byte(a.KeyID + "\x00" + a.Nonce))
 path := filepath.Join(s.Directory, hex.EncodeToString(sum[:]))
 f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
 if os.IsExist(err) { return errors.New("certificate authorization already consumed") }
 if err != nil { return fmt.Errorf("cannot record certificate authorization: %w", err) }
 // Durably claim the nonce before any privileged operation is attempted.
 if _, err = f.WriteString(a.ExpiresAt.UTC().Format(time.RFC3339Nano)+"\n"); err != nil { _ = f.Close(); return fmt.Errorf("cannot record certificate authorization: %w", err) }
 if err = f.Sync(); err != nil { _ = f.Close(); return fmt.Errorf("cannot sync certificate authorization: %w", err) }
 if err = f.Close(); err != nil { return fmt.Errorf("cannot close certificate authorization: %w", err) }
 dir, err := os.Open(s.Directory)
 if err != nil { return fmt.Errorf("cannot sync replay directory: %w", err) }
 defer dir.Close()
 if err := dir.Sync(); err != nil { return fmt.Errorf("cannot sync replay directory: %w", err) }
 return nil
}
