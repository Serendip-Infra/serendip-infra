package api

import (
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The platform's certificates (spec 034 plan decisions 2, 5 and 13): the
// served certificates' status, and the uploaded one. An upload is checked
// (it loads with its key, isn't a CA's, is for servers and valid for 7
// more days; while it's served, it names D and *.D) before its key pair
// replaces the stored one. Removing it is a delete: the authorizer records
// its Approval, and the store refuses while it's the source.

// CertificatesView is GET /v1/platform/certificates' answer.
type CertificatesView struct {
	// Certificates are the served certificates as last observed.
	Certificates []resource.CertificateStatus `json:"certificates"`
	// Imported is the uploaded certificate, if any.
	Imported *resource.ImportedCertificate `json:"imported,omitempty"`
	// Generation is the setting's; ObservedGeneration the one the
	// certificates were observed for.
	Generation         int64 `json:"generation"`
	ObservedGeneration int64 `json:"observedGeneration"`
}

// CertificateUpload is an uploaded certificate and key, PEM: the server's
// certificate first, then its intermediates. The key is never answered or
// logged.
type CertificateUpload struct {
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
}

// CertificateImport is PUT /v1/platform/certificates/imported's body.
type CertificateImport struct {
	CertificateUpload
	// Generation, when given, must be the setting's (409 otherwise).
	Generation *int64 `json:"generation,omitempty"`
}

func (h *httpsHandler) certificates(w http.ResponseWriter, r *http.Request) {
	s, err := h.o.Settings.Get(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, certificatesView(s))
}

func certificatesView(s resource.HTTPSSetting) CertificatesView {
	v := CertificatesView{Certificates: s.Status.Certificates, Imported: s.Imported, Generation: s.Generation, ObservedGeneration: s.Status.ObservedGeneration}
	if v.Certificates == nil {
		v.Certificates = []resource.CertificateStatus{}
	}
	return v
}

func (h *httpsHandler) importCertificate(w http.ResponseWriter, r *http.Request) {
	var body CertificateImport
	if !decodeStrict(w, r, &body) {
		return
	}
	s, err := h.o.Settings.Import(r.Context(), []byte(body.Certificate), []byte(body.Key), body.Generation)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, certificatesView(s))
}

// removeImported removes the uploaded certificate: 404 with none, 409
// while it's the source.
func (h *httpsHandler) removeImported(w http.ResponseWriter, r *http.Request) {
	if _, err := h.o.Settings.RemoveImported(r.Context()); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
