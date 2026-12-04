package certhelper

import (
 "os"
 "path/filepath"
 "testing"
 "time"
)

func TestReplayStoreConsume(t *testing.T) {
 now := time.Now().UTC()
 allowed := map[string]bool{"school.educraft360.com":true}
 key := []byte("0123456789abcdef0123456789abcdef")
 a, err := SignAuthorization(Authorization{Version:1,Operation:"issue_school_certificate",SchoolSlug:"school",Domain:"school.educraft360.com",Nonce:"0123456789abcdef",ExpiresAt:now.Add(time.Minute),KeyID:"active"},key,now,allowed)
 if err != nil { t.Fatal(err) }
 dir := filepath.Join(t.TempDir(),"replay")
 if err := os.Mkdir(dir,0700); err != nil { t.Fatal(err) }
 store := ReplayStore{Directory:dir}
 if err := store.Consume(a,key,now,allowed); err != nil { t.Fatal(err) }
 if err := store.Consume(a,key,now,allowed); err == nil { t.Fatal("replayed authorization accepted") }
 a.Nonce = "fedcba9876543210"
 if err := store.Consume(a,key,now,allowed); err == nil { t.Fatal("tampered authorization accepted") }
}
func TestReplayStoreRejectsUnsafeDirectory(t *testing.T) {
 now := time.Now().UTC()
 allowed := map[string]bool{"school.educraft360.com":true}
 key := []byte("0123456789abcdef0123456789abcdef")
 a, err := SignAuthorization(Authorization{Version:1,Operation:"issue_school_certificate",SchoolSlug:"school",Domain:"school.educraft360.com",Nonce:"0123456789abcdef",ExpiresAt:now.Add(time.Minute),KeyID:"active"},key,now,allowed)
 if err != nil { t.Fatal(err) }
 dir := filepath.Join(t.TempDir(),"unsafe")
 if err := os.Mkdir(dir,0755); err != nil { t.Fatal(err) }
 if err := (ReplayStore{Directory:dir}).Consume(a,key,now,allowed); err == nil { t.Fatal("unsafe directory accepted") }
}
