package restic

import (
	"bufio"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// A search lists the volumes with backups by their folders in the bucket,
// then reads each one's list of backups in a Job: that list is encrypted.
// The Job writes nothing to the vault. What it finds is in its log, since a
// termination message holds 4 KiB.

const (
	searchLabel = "serendip.dev/backup-search"
	aboutPrefix = "about-"
	pointPrefix = "rp-"
	// maxVolumes is how many volumes one search reads: a second or two each.
	maxVolumes = 500
	// maxFound caps the Job's log. The cluster starts a new log file at
	// 10 MiB and only answers with the last.
	maxFound = 9 << 20
	// maxAbout caps the names kept with one backup.
	maxAbout = 4 << 10
)

// searchScript writes a line "volume <id> <exit code>" for each volume, and
// after a 0 the tool's list, which is one line. "end" says nothing is
// missing. Three failures in a row to open a repository mean the vault
// rather than one damaged repository, so it stops there.
const searchScript = `set -u
bad=0
echo begin
for v in $SERENDIP_VOLUMES; do
  timeout 60 restic -r "$RESTIC_REPOSITORY$v" --no-lock --quiet snapshots --json >/tmp/out 2>/dev/null; rc=$?
  echo "volume $v $rc"
  case "$rc" in
    0) cat /tmp/out; echo; bad=0;;
    10|12) bad=0;;
    *) bad=$((bad+1)); if [ "$bad" = 3 ]; then exit 1; fi;;
  esac
done
echo end
`

var (
	_ reconcile.BackupSearcher = (*Provider)(nil)
	// uuidRE is what a volume's folder and a backup's ID look like. They go
	// into a shell script's word list.
	uuidRE = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	// installRE is what an install's ID looks like (sqlite.InstanceID). It
	// goes into the repository's path.
	installRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

func searchName(id string) string { return "search-" + id }

// aboutTag is a as a tag on the backup. The tool splits tags at commas, so
// it's base64. It's encrypted in the vault like the files.
func aboutTag(a resource.BackupAbout) (string, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return "", fmt.Errorf("restic: encode what the backup is of: %w", err)
	}
	return aboutPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// aboutOf reads a backup's tags: the ID it was made under, "" when it isn't
// Serendip's, and what it's of as far as it says.
func aboutOf(tags []string) (id string, a resource.BackupAbout) {
	for _, t := range tags {
		if s, ok := strings.CutPrefix(t, pointPrefix); ok && uuidRE.MatchString(s) {
			id = s
		}
		s, ok := strings.CutPrefix(t, aboutPrefix)
		if !ok || len(s) > maxAbout {
			continue
		}
		b, err := base64.RawURLEncoding.DecodeString(s)
		var got resource.BackupAbout
		if err != nil || json.Unmarshal(b, &got) != nil {
			continue
		}
		printable := true
		for _, v := range []string{got.Name, got.ComponentID, got.EnvironmentID, got.Project, got.Application, got.Component, got.Environment, got.Volume, got.MountPath} {
			printable = printable && !strings.ContainsFunc(v, unicode.IsControl)
		}
		if printable {
			a = got
		}
	}
	return id, a
}

// StartSearch implements reconcile.BackupSearcher.
func (p *Provider) StartSearch(ctx context.Context, a reconcile.BackupAccess, id string, volumes []string) (int, error) {
	if p.cluster == nil {
		return 0, reconcile.ErrBackupsUnsupported
	}
	skipped := 0
	if len(volumes) == 0 {
		var err error
		if volumes, err = p.listVolumes(ctx, a); err != nil {
			return 0, err
		}
		slices.Sort(volumes) // by when the volume was made
		skipped = max(len(volumes)-maxVolumes, 0)
		volumes = volumes[skipped:]
	}
	for _, v := range volumes {
		if !uuidRE.MatchString(v) {
			return 0, &reconcile.VaultError{Reason: reconcile.ReasonSearchFailed, Message: "a volume to search for isn't a volume's ID"}
		}
	}
	name := searchName(id)
	_, err := p.cluster.Get(ctx, jobsPath(forgetNamespace)+"/"+name)
	if err == nil {
		return skipped, nil
	}
	if !errors.Is(err, kubernetes.ErrNotFound) {
		return 0, fmt.Errorf("restic: read the search's Job: %w", err)
	}
	// With no volume the Secret's repository is the folder of them all.
	return skipped, p.startOwn(ctx, a, name, volumeFolder(""), "search", searchScript, id,
		[]object{{"name": "SERENDIP_VOLUMES", "value": strings.Join(volumes, " ")}}, map[string]string{searchLabel: id})
}

// listVolumes are the volumes with a folder in the vault.
func (p *Provider) listVolumes(ctx context.Context, a reconcile.BackupAccess) ([]string, error) {
	c, done, err := p.client(a)
	if err != nil {
		return nil, err
	}
	defer done()
	folder := strings.TrimPrefix(a.Prefix+"/volumes/", "/")
	var out []string
	next := ""
	for {
		// A page of 200 fits in maxAnswer.
		q := url.Values{"list-type": {"2"}, "max-keys": {"200"}, "prefix": {folder}, "delimiter": {"/"}}
		if next != "" {
			q.Set("continuation-token", next)
		}
		b, err := c.do(ctx, "list", http.MethodGet, "", q, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Prefixes []struct {
				Prefix string `xml:"Prefix"`
			} `xml:"CommonPrefixes"`
			Truncated bool   `xml:"IsTruncated"`
			Next      string `xml:"NextContinuationToken"`
		}
		if err := xml.Unmarshal(b, &page); err != nil {
			return nil, fail(reconcile.ReasonUnexpectedAnswer, "the store's list of the vault can't be read")
		}
		for _, f := range page.Prefixes {
			if v := strings.TrimSuffix(strings.TrimPrefix(f.Prefix, folder), "/"); uuidRE.MatchString(v) {
				out = append(out, v)
			}
		}
		if !page.Truncated {
			return out, nil
		}
		if page.Next == "" || page.Next == next {
			return nil, fail(reconcile.ReasonUnexpectedAnswer, "the store's list of the vault doesn't end")
		}
		next = page.Next
	}
}

// ObserveSearch implements reconcile.BackupSearcher.
func (p *Provider) ObserveSearch(ctx context.Context, id string) (reconcile.SearchObservation, error) {
	if p.cluster == nil {
		return reconcile.SearchObservation{}, reconcile.ErrBackupsUnsupported
	}
	label := labelled(searchLabel, id)
	run, err := p.observe(ctx, forgetNamespace, searchName(id), label, searchOutcome)
	obs := reconcile.SearchObservation{BackupObservation: run}
	if err != nil || !run.Done || run.Reason != "" {
		return obs, err
	}
	pods, err := p.cluster.List(ctx, "/api/v1/namespaces/"+forgetNamespace+"/pods"+label)
	if err != nil {
		return obs, fmt.Errorf("restic: find the search's pod: %w", err)
	}
	if len(pods) == 0 {
		return reconcile.SearchObservation{}, nil
	}
	body, err := p.cluster.Stream(ctx, "/api/v1/namespaces/"+forgetNamespace+"/pods/"+url.PathEscape(pods[0].Metadata.Name)+
		"/log?container=search&limitBytes="+strconv.Itoa(maxFound+1))
	if errors.Is(err, kubernetes.ErrNotFound) {
		return reconcile.SearchObservation{}, nil
	}
	if err != nil {
		return obs, fmt.Errorf("restic: read what the search found: %w", err)
	}
	defer body.Close()
	if err := readFound(io.LimitReader(body, maxFound+1), &obs); err != nil {
		return obs, fmt.Errorf("restic: read what the search found: %w", err)
	}
	return obs, nil
}

func searchOutcome(t terminated) reconcile.BackupObservation {
	obs := reconcile.BackupObservation{Found: true, Done: true}
	switch {
	case t.Reason == "OOMKilled":
		obs.Reason, obs.Message = reconcile.ReasonOutOfMemory, "the search ran out of memory"
	case t.ExitCode > 128: // by a signal, such as at its time limit
		obs.Reason, obs.Message = reconcile.ReasonSearchFailed, fmt.Sprintf("the search was stopped before it ended (exit code %d)", t.ExitCode)
	case t.ExitCode != 0:
		obs.Reason, obs.Message = reconcile.ReasonUnreachable, "the search couldn't open the vault from the node it ran on"
	}
	return obs
}

// readFound reads searchScript's output into obs. Only a read that failed is
// an error, which asks for another try.
func readFound(r io.Reader, obs *reconcile.SearchObservation) error {
	failed := func(reason, message string) {
		obs.Backups, obs.Unread = nil, nil
		obs.Reason, obs.Message = reason, message
	}
	in := bufio.NewScanner(r)
	in.Buffer(nil, maxFound+1)
	first, last, volume, opened, wrongKey := "", "", "", 0, 0
	for in.Scan() {
		line := strings.TrimSpace(in.Text())
		if line == "" {
			continue
		}
		first, last = cmp.Or(first, line), line
		if rest, ok := strings.CutPrefix(line, "volume "); ok {
			id, code, _ := strings.Cut(rest, " ")
			volume = ""
			unread := func(reason, message string) {
				obs.Unread = append(obs.Unread, resource.FoundVolume{Volume: id, Reason: reason, Message: message})
			}
			switch code {
			case "0":
				volume = id
				opened++
			case "10": // a backup that was cut short before it held anything
			case "12":
				wrongKey++
				unread(reconcile.ReasonWrongKey, "its backups were made with another encryption key")
			default:
				unread(reconcile.ReasonUnreachable, "its backups couldn't be opened (exit code "+code+")")
			}
			continue
		}
		if volume == "" || line[0] != '[' {
			continue
		}
		var list []struct {
			ID      string    `json:"id"`
			Time    time.Time `json:"time"`
			Tags    []string  `json:"tags"`
			Summary struct {
				End   time.Time `json:"backup_end"`
				Files int64     `json:"total_files_processed"`
				Bytes int64     `json:"total_bytes_processed"`
			} `json:"summary"`
		}
		if json.Unmarshal([]byte(line), &list) != nil {
			// Cut off when there's no "end" after it, which fails the lot.
			obs.Unread = append(obs.Unread, resource.FoundVolume{Volume: volume, Reason: reconcile.ReasonUnexpectedAnswer, Message: "the list of its backups can't be read"})
			volume = ""
			continue
		}
		for _, s := range list {
			id, about := aboutOf(s.Tags)
			if id == "" || s.ID == "" {
				continue // not one of Serendip's
			}
			end := s.Summary.End
			if end.IsZero() {
				end = s.Time
			}
			obs.Backups = append(obs.Backups, reconcile.FoundBackup{ID: id, Volume: volume, Snapshot: s.ID,
				StartedAt: s.Time.UTC(), EndedAt: end.UTC(), SizeBytes: s.Summary.Bytes, Files: s.Summary.Files, About: about})
		}
		volume = "" // a volume has one list
	}
	if err := in.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
		return err
	}
	switch {
	case first != "begin" || last != "end":
		failed(reconcile.ReasonSearchFailed, "the vault holds too many backups to list at once; name the volumes to search for")
	case opened == 0 && wrongKey > 0 && wrongKey == len(obs.Unread):
		failed(reconcile.ReasonWrongKey, "every backup in the vault was made with another encryption key than the vault has now, so none can be read")
	}
	return nil
}

// RemoveSearch implements reconcile.BackupSearcher.
func (p *Provider) RemoveSearch(ctx context.Context, id string) (bool, error) {
	return p.remove(ctx, searchLabel, id)
}
