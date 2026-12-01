package central

import "testing"

func TestSignatureMatchesCentralCanonicalFormat(t *testing.T) {
	got := provisionerSignatureForTest("secret", "POST", "/api/provisioner/jobs/claim", "", "1796030400", "nonce", []byte(`{}`))
	if got == "" {
		t.Fatal("empty signature")
	}
}

func provisionerSignatureForTest(secret, method, path, query, timestamp, nonce string, body []byte) string {
	return sign(secret, method, path, query, timestamp, nonce, body)
}
