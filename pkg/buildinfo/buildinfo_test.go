package buildinfo

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func TestVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	msg := []byte("abc  branchwall-agent_linux_amd64\n")
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg))
	key := base64.StdEncoding.EncodeToString(pub)
	if !verify(key, msg, sig+"\n") {
		t.Fatal("good signature refused")
	}
	if verify(key, append(msg, 'x'), sig) || verify(key, msg, "AAAA") || verify("bad", msg, sig) {
		t.Fatal("bad input accepted")
	}
}

func TestReleaseKeyMatchesFile(t *testing.T) {
	b, err := os.ReadFile("../../deploy/release-key.pub")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != ReleaseKey {
		t.Fatal("deploy/release-key.pub and buildinfo.ReleaseKey differ")
	}
	if k, err := base64.StdEncoding.DecodeString(ReleaseKey); err != nil || len(k) != ed25519.PublicKeySize {
		t.Fatal("ReleaseKey is not an Ed25519 public key")
	}
}

func TestDefaults(t *testing.T) {
	if Official() || Version != "dev" {
		t.Fatal("a test build must be a self-built dev build")
	}
}
