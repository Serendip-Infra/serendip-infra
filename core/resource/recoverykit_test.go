package resource_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

const kitCA = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUQ\n-----END CERTIFICATE-----"

func fullKit() resource.RecoveryKitText {
	return resource.RecoveryKitText{
		Install: strings.Repeat("ab", 16), Endpoint: "https://s3.example.test:3900", Bucket: "backups", Prefix: "serendip/one",
		Region: "garage", CACertificate: kitCA, AccessKey: "GK31c2f218a2e44f485b94239e", SecretKey: "b892c0665f0ada8a4755dae98baa3b133590e11dae3bcc1f9d6a3c6ce1d4e2bd",
		EncryptionKey: "ABCD-EFGH-IJKL-MNOP-QRST-UVWX-YZ23-4567",
	}
}

func TestRecoveryKitRoundTrip(t *testing.T) {
	for name, k := range map[string]resource.RecoveryKitText{
		"full": fullKit(),
		"minimal": func() resource.RecoveryKitText {
			k := fullKit()
			k.Prefix, k.Region, k.CACertificate = "", "", ""
			return k
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			text, err := k.Text()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(text, "check: "+k.CheckCode()+"\n") {
				t.Fatalf("the kit doesn't end with its check code:\n%s", text)
			}
			for _, crlf := range []bool{false, true} {
				in := text
				if crlf {
					in = strings.ReplaceAll(text, "\n", "\r\n")
				}
				got, err := resource.ParseRecoveryKit(in)
				if err != nil {
					t.Fatalf("crlf %v: %v", crlf, err)
				}
				if got != k {
					t.Fatalf("crlf %v: read back a different kit", crlf)
				}
			}
		})
	}
}

// Every change a copy by hand could make is caught, and the error names no
// value.
// A certificate however it was pasted reads back to the same check code.
func TestRecoveryKitCertificateRoundTrip(t *testing.T) {
	for name, ca := range map[string]string{
		"indented":       "  -----BEGIN CERTIFICATE-----\n    MIIBszCCAVmgAwIBAgIUQ\n  -----END CERTIFICATE-----",
		"blank line":     "-----BEGIN CERTIFICATE-----\n\nMIIBszCCAVmgAwIBAgIUQ\n-----END CERTIFICATE-----\n\n",
		"CRLF":           strings.ReplaceAll(kitCA, "\n", "\r\n"),
		"trailing space": "-----BEGIN CERTIFICATE----- \nMIIBszCCAVmgAwIBAgIUQ\t\n-----END CERTIFICATE-----",
	} {
		t.Run(name, func(t *testing.T) {
			k := fullKit()
			k.CACertificate = ca
			text, err := k.Text()
			if err != nil {
				t.Fatal(err)
			}
			for _, edit := range []func(string) string{
				func(s string) string { return s },
				func(s string) string { return strings.ReplaceAll(s, "\n  \n", "\n\n") }, // an editor strips blank lines' spaces
				func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") },
			} {
				got, err := resource.ParseRecoveryKit(edit(text))
				if err != nil || got.CheckCode() != k.CheckCode() || got.CACertificate != kitCA {
					t.Fatalf("read back: %v, CA %q", err, got.CACertificate)
				}
			}
		})
	}
	k := fullKit()
	k.CACertificate = "-----BEGIN CERTIFICATE-----\nMIIB\rszCC\n-----END CERTIFICATE-----"
	if _, err := k.Text(); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("a lone carriage return: %v", err)
	}
	// An indented field after the certificate is still a field.
	text, _ := fullKit().Text()
	if _, err := resource.ParseRecoveryKit(strings.Replace(text, "check:", "  check:", 1)); err != nil {
		t.Errorf("an indented check line: %v", err)
	}
}

func TestRecoveryKitRefused(t *testing.T) {
	k := fullKit()
	text, err := k.Text()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"one character changed": strings.Replace(text, "bucket: backups", "bucket: backupz", 1),
		"a line dropped":        strings.Replace(text, "region: garage\n", "", 1),
		"cut short":             text[:strings.Index(text, "check:")],
		"no format":             strings.Replace(text, "format: 1\n", "", 1),
		"newer format":          strings.Replace(text, "format: 1\n", "format: 2\n", 1),
		"unknown field":         strings.Replace(text, "format: 1\n", "format: 1\ncolour: blue\n", 1),
		"field twice":           strings.Replace(text, "format: 1\n", "format: 1\nbucket: backups\n", 1),
		"not a field line":      strings.Replace(text, "format: 1\n", "format: 1\njust words\n", 1),
		"not a kit":             "hello",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := resource.ParseRecoveryKit(in)
			if !errors.Is(err, resource.ErrRecoveryKit) {
				t.Fatalf("got %v, want ErrRecoveryKit", err)
			}
			for _, secret := range []string{k.SecretKey, k.AccessKey, k.EncryptionKey, "colour", "blue"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("the error quotes a secret: %v", err)
				}
			}
		})
	}
	// The words above the fields can change.
	if _, err := resource.ParseRecoveryKit(strings.Replace(text, "# Serendip recovery kit", "# My notes\n# Serendip recovery kit", 1)); err != nil {
		t.Fatalf("a comment added: %v", err)
	}
}

func TestRecoveryKitValidate(t *testing.T) {
	for name, change := range map[string]func(*resource.RecoveryKitText){
		"no install":         func(k *resource.RecoveryKitText) { k.Install = "" },
		"install not an ID":  func(k *resource.RecoveryKitText) { k.Install = "my-install" },
		"no secret key":      func(k *resource.RecoveryKitText) { k.SecretKey = "" },
		"two-line key":       func(k *resource.RecoveryKitText) { k.EncryptionKey = "abc\ndef" },
		"space around value": func(k *resource.RecoveryKitText) { k.Bucket = " backups" },
	} {
		t.Run(name, func(t *testing.T) {
			k := fullKit()
			change(&k)
			if _, err := k.Text(); !errors.Is(err, resource.ErrValidation) {
				t.Fatalf("got %v, want a validation error", err)
			}
		})
	}
}

func TestRecoveryKitHidden(t *testing.T) {
	k := fullKit()
	for _, s := range []string{fmt.Sprint(k), fmt.Sprintf("%v %+v %#v %s", k, k, k, k)} {
		if strings.Contains(s, k.SecretKey) || strings.Contains(s, k.EncryptionKey) {
			t.Fatalf("printing the kit shows it: %s", s)
		}
	}
}
