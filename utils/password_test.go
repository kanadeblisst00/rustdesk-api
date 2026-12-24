package utils

import "testing"

func TestVerifyPassword(t *testing.T) {
	hash, err := EncryptPassword("pass")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, "pass") || VerifyPassword(hash, "wrong") {
		t.Fatal("incorrect bcrypt result")
	}
	for _, invalid := range []string{"", "bad-hash", "00000000000000000000000000000000"} {
		if VerifyPassword(invalid, "pass") {
			t.Fatal("unexpected non-bcrypt login")
		}
	}
}
