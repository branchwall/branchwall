// Command sign signs and verifies a release's checksums.txt with Ed25519.
// No dependencies outside this module, so the release workflow can `go run` it.
//
// The signature file (checksums.txt.sig) is the base64 of the Ed25519
// signature over the exact bytes of checksums.txt, plus a newline: the format
// pkg/buildinfo.VerifyChecksums and deploy/install-agent.* read.
//
// checksums.txt must name its release in a "# version: vX.Y.Z" line
// (buildinfo.VersionLinePrefix): the signature then covers the version too,
// so an older signed release cannot be passed off as another. sign refuses
// to sign a file without one; -version (or -stamp) writes it.
//
// Keys are base64 text files: the private key is the 32-byte seed (a 64-byte
// private key is accepted too), the public key is 32 bytes, as in
// deploy/release-key.pub.
//
//	sign [-version vX.Y.Z] [-key-env NAME | -key FILE] [-sig OUT] checksums.txt
//	    sign; the key comes from $BW_RELEASE_SIGNING_KEY by default.
//	    Writes checksums.txt.sig unless -sig says otherwise (- is stdout).
//	    With -version, first adds the version line if the file has none,
//	    and fails if it names another version.
//	sign -stamp vX.Y.Z checksums.txt
//	    only add the version line (no key needed; for make dist). Fails if
//	    the file already names another version.
//	sign -verify -key deploy/release-key.pub [-version vX.Y.Z] [-sig checksums.txt.sig] checksums.txt
//	    exit 0 if the signature is good (and the signed version is -version,
//	    when given), 1 if not.
//	sign -public [-key-env NAME | -key FILE]
//	    print the public key for a private key (to check or rotate keys).
//	sign -generate FILE
//	    write a new private key (mode 600) to FILE and print its public key.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/branchwall/branchwall/pkg/buildinfo"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(stderr)
	verify := fs.Bool("verify", false, "verify instead of sign; -key is then the public key file")
	public := fs.Bool("public", false, "print the public key of the private key and exit")
	generate := fs.String("generate", "", "write a new private key to this `file` and print its public key")
	keyFile := fs.String("key", "", "key `file` (base64); for signing, overrides -key-env")
	keyEnv := fs.String("key-env", "BW_RELEASE_SIGNING_KEY", "environment `variable` holding the base64 private key")
	sigFile := fs.String("sig", "", "signature `file` (default: the input file name + .sig; - for stdout when signing)")
	version := fs.String("version", "", "the release `vX.Y.Z` checksums.txt belongs to: added when missing, checked when present")
	stamp := fs.String("stamp", "", "only add the version line for `vX.Y.Z` to checksums.txt, then exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "sign:", err)
		return 1
	}

	switch {
	case *generate != "":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return fail(err)
		}
		f, err := os.OpenFile(*generate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fail(err)
		}
		if _, err := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed())); err != nil {
			f.Close()
			return fail(err)
		}
		if err := f.Close(); err != nil {
			return fail(err)
		}
		fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(pub))
		return 0

	case *public:
		priv, err := privateKey(*keyFile, *keyEnv)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintln(stdout, base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
		return 0
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: sign [-verify] [-key FILE] [-sig FILE] checksums.txt (see the source for more)")
		return 2
	}
	in := fs.Arg(0)
	msg, err := os.ReadFile(in)
	if err != nil {
		return fail(err)
	}
	sigPath := *sigFile
	if sigPath == "" {
		sigPath = in + ".sig"
	}

	if *stamp != "" {
		if *verify || *version != "" {
			return fail(errors.New("-stamp goes alone"))
		}
		stamped, err := stampVersion(msg, *stamp, false)
		if err != nil {
			return fail(err)
		}
		if err := os.WriteFile(in, stamped, 0o644); err != nil {
			return fail(err)
		}
		return 0
	}

	if *verify {
		if *keyFile == "" {
			return fail(errors.New("-verify needs -key with the public key file"))
		}
		pub, err := readKey(*keyFile, ed25519.PublicKeySize)
		if err != nil {
			return fail(err)
		}
		sig, err := os.ReadFile(sigPath)
		if err != nil {
			return fail(err)
		}
		if !Verify(ed25519.PublicKey(pub), msg, string(sig)) {
			return fail(fmt.Errorf("BAD signature: %s does not verify %s with %s", sigPath, in, *keyFile))
		}
		signed, ok := buildinfo.ChecksumsVersion(msg)
		if *version != "" && (!ok || !buildinfo.SameVersion(signed, *version)) {
			return fail(fmt.Errorf("%s is signed, but names version %q, not %s", in, signed, *version))
		}
		if !ok {
			fmt.Fprintf(stderr, "sign: warning: %s names no release version (no %q line)\n", in, buildinfo.VersionLinePrefix+"vX.Y.Z")
		}
		fmt.Fprintf(stderr, "sign: good signature on %s (%s), version %s\n", in, *keyFile, signed)
		return 0
	}

	priv, err := privateKey(*keyFile, *keyEnv)
	if err != nil {
		return fail(err)
	}
	if *version != "" {
		stamped, err := stampVersion(msg, *version, true)
		if err != nil {
			return fail(err)
		}
		if string(stamped) != string(msg) {
			if err := os.WriteFile(in, stamped, 0o644); err != nil {
				return fail(err)
			}
			msg = stamped
		}
	}
	signed, ok := buildinfo.ChecksumsVersion(msg)
	if !ok {
		return fail(fmt.Errorf("%s names no release version (one %q line); pass -version vX.Y.Z", in, buildinfo.VersionLinePrefix+"vX.Y.Z"))
	}
	if _, ok := buildinfo.CompareSemver(signed, signed); !ok || !strings.HasPrefix(signed, "v") {
		return fail(fmt.Errorf("%s names version %q; a signed release needs a tag like v1.2.3", in, signed))
	}
	out := Sign(priv, msg)
	if sigPath == "-" {
		_, err = io.WriteString(stdout, out)
	} else {
		err = os.WriteFile(sigPath, []byte(out), 0o644)
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

// stampVersion returns checksums with a version line for version first,
// unless it has one for that version already. Another version, or more than
// one line, is an error. release asks for a release tag (v1.2.3[-rc.1]);
// otherwise any build version make dist may use (git describe) will do.
func stampVersion(checksums []byte, version string, release bool) ([]byte, error) {
	line := buildinfo.VersionLinePrefix + version + "\n"
	if _, ok := buildinfo.ChecksumsVersion([]byte(line)); !ok {
		return nil, fmt.Errorf("%q is not a version", version)
	}
	if _, ok := buildinfo.CompareSemver(version, version); release && (!ok || !strings.HasPrefix(version, "v")) {
		return nil, fmt.Errorf("%q is not a release tag like v1.2.3", version)
	}
	if strings.Contains(string(checksums), buildinfo.VersionLinePrefix) {
		have, ok := buildinfo.ChecksumsVersion(checksums)
		if !ok || !buildinfo.SameVersion(have, version) {
			return nil, fmt.Errorf("checksums.txt already names version %q, not %s", have, version)
		}
		return checksums, nil
	}
	return append([]byte(line), checksums...), nil
}

// Sign returns the signature file contents for msg: base64 and a newline.
func Sign(priv ed25519.PrivateKey, msg []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, msg)) + "\n"
}

// Verify checks sig (the signature file's contents) over msg.
func Verify(pub ed25519.PublicKey, msg []byte, sig string) bool {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig))
	return err == nil && len(b) == ed25519.SignatureSize && ed25519.Verify(pub, msg, b)
}

// privateKey reads the private key from file, or else from the environment
// variable env. A missing key is an error, never a silent skip.
func privateKey(file, env string) (ed25519.PrivateKey, error) {
	var text, from string
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		text, from = string(b), file
	} else {
		text, from = os.Getenv(env), "$"+env
		if strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("no signing key: %s is empty or unset", from)
		}
	}
	b, err := parseKey(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", from, err)
	}
	switch len(b) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(b), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(b), nil
	}
	return nil, fmt.Errorf("%s: want a %d-byte seed or %d-byte private key, got %d bytes", from, ed25519.SeedSize, ed25519.PrivateKeySize, len(b))
}

func readKey(file string, size int) ([]byte, error) {
	t, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	b, err := parseKey(string(t))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(b) != size {
		return nil, fmt.Errorf("%s: want a %d-byte key, got %d bytes", file, size, len(b))
	}
	return b, nil
}

// parseKey decodes base64 key text; the error never includes the text.
func parseKey(text string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, errors.New("not valid base64")
	}
	return b, nil
}
