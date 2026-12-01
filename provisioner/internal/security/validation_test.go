package security

import "testing"

func TestValidationRejectsUnsafeValues(t *testing.T) {
	if Slug("../demo") == nil {
		t.Fatal("unsafe slug accepted")
	}
	if SQLIdentifier("school;drop") == nil {
		t.Fatal("unsafe SQL identifier accepted")
	}
	if Domain("http://demo.example.com", nil) == nil {
		t.Fatal("non-HTTPS domain accepted")
	}
}
