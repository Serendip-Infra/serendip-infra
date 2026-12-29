package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// ObjectMetadata is what ListMetadata reads of an object.
type ObjectMetadata struct {
	Name          string            `json:"name"`
	Namespace     string            `json:"namespace"`
	Labels        map[string]string `json:"labels"`
	ManagedFields []ManagedFields   `json:"managedFields"`
}

// ManagedFields is the cluster's record of what one tool last wrote to an
// object, and still owns: a field that another tool wrote since isn't here.
type ManagedFields struct {
	// Manager is the name the tool gave itself. The cluster doesn't check it.
	Manager string `json:"manager"`
	// Operation is Apply or Update.
	Operation   string          `json:"operation"`
	Subresource string          `json:"subresource"`
	Time        time.Time       `json:"time"`
	FieldsV1    json.RawMessage `json:"fieldsV1"`
}

const (
	metadataList = "application/json;as=PartialObjectMetadataList;v=v1;g=meta.k8s.io"
	metadataPage = 500
)

// ListMetadata calls each with every object's metadata at a collection path.
// The rest of the objects stays in the cluster. It reads from the API server's
// cache (resourceVersion 0), which can be a moment behind: K3s takes a tenth
// of a second and more to be sure it's current, for every list, even an empty
// one. From its cache an API server may ignore the page size and answer the
// whole collection at once (RP-357).
func (c *Client) ListMetadata(ctx context.Context, path string, each func(ObjectMetadata) error) error {
	next := ""
	for {
		q := url.Values{"limit": {fmt.Sprint(metadataPage)}}
		if next == "" {
			q.Set("resourceVersion", "0")
		} else { // a next page says itself what it's a page of
			q.Set("continue", next)
		}
		var err error
		if next, err = c.metadataPage(ctx, path+"?"+q.Encode(), each); err != nil || next == "" {
			return err
		}
	}
}

func (c *Client) metadataPage(ctx context.Context, path string, each func(ObjectMetadata) error) (next string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return "", fmt.Errorf("kubernetes: build GET %s request: %w", path, err)
	}
	req.Header.Set("Accept", metadataList)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("kubernetes: GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return "", unexpectedStatus(resp)
	}
	var list struct {
		Metadata struct {
			Continue string `json:"continue"`
		} `json:"metadata"`
		Items []struct {
			Metadata ObjectMetadata `json:"metadata"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", fmt.Errorf("kubernetes: decode GET %s response: %w", path, err)
	}
	for _, i := range list.Items {
		if err := each(i.Metadata); err != nil {
			return "", err
		}
	}
	return list.Metadata.Continue, nil
}
