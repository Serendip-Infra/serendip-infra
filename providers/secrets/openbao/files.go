package openbao

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// Secret files' source (spec 036 plan decision 5): the parameters of the
// SecretProviderClass the platform applies for a Deployment with secret
// files. OpenBao's CSI provider (the secretfiles package) reads them on the
// pod's node: it signs in with the pod's own token, for the identity's
// role, over TLS with the CA the package mounts, and writes each object as
// a file. syncSecret is the platform's to leave off: no value reaches a
// cluster Secret.

var _ reconcile.SecretFilesSourcer = (*Provider)(nil)

// filesProviderName is the CSI provider's name, as a SecretProviderClass
// names it.
const filesProviderName = "openbao"

// fileObject is one file in the provider's objects parameter.
type fileObject struct {
	ObjectName string `json:"objectName"`
	SecretPath string `json:"secretPath"`
	SecretKey  string `json:"secretKey"`
}

// SecretFilesSource is the mount source for a's pods' files: each file is
// a key of a Secret's value, read from the same path a's policy grants
// (valuePath). The objects parameter is YAML to the provider; it's written
// as JSON, which YAML reads the same, so no name or path is quoted by
// hand. It calls nothing.
func (p *Provider) SecretFilesSource(_ context.Context, a reconcile.WorkloadAccess, files []reconcile.SecretFileRef) (reconcile.MountSource, error) {
	if err := checkPrincipalID(a.PrincipalID); err != nil {
		return reconcile.MountSource{}, err
	}
	if len(files) == 0 {
		return reconcile.MountSource{}, fmt.Errorf("%w: secret files: none named", errBadWorkloadAccess)
	}
	objects := make([]fileObject, len(files))
	for i, f := range files {
		if f.Name == "" || f.Key == "" || f.Secret.Metadata.ID == "" {
			return reconcile.MountSource{}, fmt.Errorf("%w: secret file %d: a name, a Secret and a key are required", errBadWorkloadAccess, i)
		}
		objects[i] = fileObject{ObjectName: f.Name, SecretPath: valuePath(f.Secret), SecretKey: f.Key}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(objects); err != nil {
		return reconcile.MountSource{}, fmt.Errorf("openbao: encode secret files: %w", err)
	}
	return reconcile.MountSource{
		Provider: filesProviderName,
		Parameters: map[string]string{
			"roleName":      workloadName(a.PrincipalID),
			"baoAddress":    workloadAddress,
			"baoCACertPath": FilesCADir + "/ca.crt",
			// The driver asks the API server for a token with this audience
			// (the package's tokenRequests), and the provider signs in with
			// it.
			"audience": workloadAudience,
			"objects":  string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))),
		},
	}, nil
}

// FileRefresh says how a changed value reaches a mounted file under the
// secret-files package's settings: "files refresh within about 3m30s of
// a change", or that refresh is off. Stored settings were checked when
// written; ones that can't be read count as the defaults.
func FileRefresh(settings json.RawMessage) string {
	s, err := parseFileSettings(settings)
	if err != nil {
		s = fileSettings{rotate: true, every: DefaultPollInterval}
	}
	return s.refresh()
}
