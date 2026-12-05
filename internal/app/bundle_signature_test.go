// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/signature"
)

// Keys of another instance: its Ed25519 key of before spec 112 and its SLH-DSA key after.
var (
	otherLegacyKey = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{4}, ed25519.SeedSize))
	otherLegacy    = otherLegacyKey.Public().(ed25519.PublicKey)
)

func otherSigner(t *testing.T) *signature.Signer {
	t.Helper()
	s, err := signature.NewSigner(bytes.Repeat([]byte{4}, signature.SeedSize))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func fingerprint(public []byte) string {
	sum := sha256.Sum256(public)
	return hex.EncodeToString(sum[:])
}

// resignBundle writes data again with its manifest changed by edit and signed by sign, as
// another instance, or a release before spec 112, would have made it.
func resignBundle(t *testing.T, data []byte, edit func(m map[string]any), sign func(raw []byte) []byte) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	var manifest map[string]any
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		switch f.Name {
		case "manifest.json":
			if err := json.Unmarshal(body, &manifest); err != nil {
				t.Fatal(err)
			}
			continue
		case "manifest.sig":
			continue
		}
		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	edit(manifest)
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{"manifest.json": raw, "manifest.sig": sign(raw)} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// asOldRelease makes the manifest one of a release before spec 112, signed with Ed25519.
func asOldRelease(m map[string]any) {
	m["version"] = 9
	m["public_key"] = base64.StdEncoding.EncodeToString(otherLegacy)
	delete(m, "signature_algorithm")
	delete(m, "legacy_public_key")
	delete(m, "endorsement")
}

func ed25519Sign(raw []byte) []byte { return ed25519.Sign(otherLegacyKey, raw) }

// importReport uploads a bundle and reads the report of the import.
func importReport(t *testing.T, e *env, admin *user, data []byte) (string, map[string]any) {
	t.Helper()
	_, got := admin.post("/api/v1/admin/bundles?filename=b.zip", data)
	e.runJobs()
	id := got["id"].(string)
	return id, admin.ok("GET", "/api/v1/imports/"+id, nil)
}

func (e *env) auditDetails(action string) []map[string]any {
	e.t.Helper()
	evs, err := audit.List(context.Background(), e.app.Pool(), audit.Filter{Action: action, Limit: 500})
	if err != nil {
		e.t.Fatal(err)
	}
	out := make([]map[string]any, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.Details)
	}
	return out
}

// A bundle made now is signed with SLH-DSA, and the report says so.
func TestABundleIsSignedWithSLHDSA(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	data := bundleOf(t, owner, space)
	files := zipNames(t, data)
	if len(files["manifest.sig"]) != signature.Size {
		t.Fatalf("the signature has %d bytes", len(files["manifest.sig"]))
	}
	var manifest map[string]any
	if err := json.Unmarshal([]byte(files["manifest.json"]), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest["version"] != float64(10) || manifest["signature_algorithm"] != string(signature.SLHDSASHAKE256s) {
		t.Fatalf("the manifest: version %v, %v", manifest["version"], manifest["signature_algorithm"])
	}
	_, run := importReport(t, e, admin, data)
	report := run["report"].(map[string]any)
	if run["state"] != "ready" || report["signature_algorithm"] != string(signature.SLHDSASHAKE256s) {
		t.Fatalf("%+v", run)
	}
	key := admin.ok("GET", "/api/v1/admin/bundles/key", nil)
	if key["fingerprint"] != report["signer"] || key["algorithm"] != string(signature.SLHDSASHAKE256s) ||
		key["previous_fingerprint"] == "" || key["previous_fingerprint"] == key["fingerprint"] {
		t.Fatalf("the key of this instance: %+v", key)
	}
}

// A bundle of a release before spec 112 is still read, and its report and audit event say its
// signature is classical (spec 112, D13).
func TestAnOldEd25519BundleStillImportsAndSaysSo(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	data := resignBundle(t, bundleOf(t, owner, space), asOldRelease, ed25519Sign)
	id, run := importReport(t, e, admin, data)
	report := run["report"].(map[string]any)
	if run["state"] != "ready" || report["signature_algorithm"] != string(signature.Ed25519) ||
		!strings.Contains(mustJSON(t, report["warnings"]), "classical") {
		t.Fatalf("an old bundle: %+v", run)
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"fingerprint": fingerprint(otherLegacy), "space_key": "OLD"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	details := e.auditDetails("bundle.imported")
	if len(details) != 1 || details[0]["signature_algorithm"] != string(signature.Ed25519) {
		t.Fatalf("the audit of an old bundle: %+v", details)
	}
}

// A changed signature, or an Ed25519 signature on a bundle of version 10, is refused: a bundle
// cannot pass for older to be checked with the classical algorithm.
func TestATamperedBundleSignatureIsRefused(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	data := bundleOf(t, owner, space)
	for name, bundle := range map[string][]byte{
		"a changed byte": changeOneByte(t, data, "manifest.sig"),
		"Ed25519 on version 10": resignBundle(t, data, func(m map[string]any) {
			m["public_key"] = base64.StdEncoding.EncodeToString(otherLegacy)
		}, ed25519Sign),
		"a version 10 that names Ed25519": resignBundle(t, data, func(m map[string]any) {
			m["public_key"] = base64.StdEncoding.EncodeToString(otherLegacy)
			m["signature_algorithm"] = string(signature.Ed25519)
		}, ed25519Sign),
	} {
		if _, run := importReport(t, e, admin, bundle); run["state"] != "failed" ||
			!strings.Contains(mustJSON(t, run["report"]), "signature of this bundle is wrong") {
			t.Fatalf("%s: %+v", name, run)
		}
	}
}

// An instance trusted by its old Ed25519 fingerprint stays trusted when its new key carries the
// endorsement of that old key; an endorsement by another key is not followed (spec 112, D12).
func TestATrustedOldFingerprintIsFollowedThroughTheEndorsement(t *testing.T) {
	e, admin, owner, space := bundleSetup(t)
	data := bundleOf(t, owner, space)
	other := otherSigner(t)
	asOther := func(endorser ed25519.PrivateKey) []byte {
		return resignBundle(t, data, func(m map[string]any) {
			m["public_key"] = base64.StdEncoding.EncodeToString(other.Public().Key)
			m["legacy_public_key"] = base64.StdEncoding.EncodeToString(otherLegacy)
			m["endorsement"] = base64.StdEncoding.EncodeToString(ed25519.Sign(endorser, signature.SwitchMessage(other.Public())))
		}, func(raw []byte) []byte {
			sig, err := other.Sign(signature.ContextBundle, raw)
			if err != nil {
				t.Fatal(err)
			}
			return sig
		})
	}

	stranger := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{5}, ed25519.SeedSize))
	id, run := importReport(t, e, admin, asOther(stranger))
	if report := run["report"].(map[string]any); run["state"] != "ready" || report["endorsed_by"] != nil {
		t.Fatalf("an endorsement by another key was followed: %+v", run)
	}
	admin.want(400, "PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"fingerprint": fingerprint(otherLegacy)})

	id, run = importReport(t, e, admin, asOther(otherLegacyKey))
	if report := run["report"].(map[string]any); report["endorsed_by"] != fingerprint(otherLegacy) {
		t.Fatalf("the endorsement of the old key: %+v", run)
	}
	admin.ok("PUT", "/api/v1/imports/"+id+"/mapping", map[string]any{"fingerprint": fingerprint(otherLegacy), "space_key": "MOVED"})
	if done := admin.carryOut(id); done["state"] != "done" {
		t.Fatalf("%+v", done)
	}
	details := e.auditDetails("bundle.imported")
	if !slices.ContainsFunc(details, func(d map[string]any) bool { return d["endorsed_by"] == fingerprint(otherLegacy) }) {
		t.Fatalf("the audit does not say the trust came through the endorsement: %+v", details)
	}
}
