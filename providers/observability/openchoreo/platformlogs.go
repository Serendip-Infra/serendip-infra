package openchoreo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The platform's own logs (spec 036 plan decision 15): another
// capability's workload, such as the Secrets provider's audit, read from
// the logs store by SQL, as the connection records are. The log collector
// keeps every container's lines but kube-system's in the default stream,
// with the pod's namespace, name and container as fields (seen live,
// T011).

// maxPlatformSeen bounds a cursor's count of lines already returned at its
// time, so a page asks the store for at most limit+maxPlatformSeen lines.
const maxPlatformSeen = 4 * reconcile.MaxLogQueryLimit

// containerLogsStream is the stream the log collector writes container
// lines to (fluent-bit.conf's output URI).
const containerLogsStream = "default"

// platformLogs reads the default stream.
type platformLogs struct {
	client *kubernetes.Client
	// http, when set, replaces the port-forward (tests).
	http *http.Client
}

// platformLogRow is one stored line.
type platformLogRow struct {
	Timestamp int64  `json:"_timestamp"`
	Log       string `json:"log"`
}

var _ reconcile.PlatformLogSearcher = (*Provider)(nil)

// SearchPlatformLogs reads src's stored lines, newest first, one page per
// call, paged by the same cursor as SearchLogs. Each line must hold every
// phrase of src and q.Text.
func (p *Provider) SearchPlatformLogs(ctx context.Context, src reconcile.PlatformLogSource, q reconcile.LogQuery) (reconcile.LogPage, error) {
	phrases := src.Phrases
	if q.Text != "" {
		phrases = append(append([]string(nil), phrases...), q.Text)
	}
	if err := checkPlatformSource(src, phrases); err != nil {
		return reconcile.LogPage{}, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultLogLimit
	}
	limit = min(limit, reconcile.MaxLogQueryLimit)
	cur, err := reconcile.DecodeLogCursor(q.Before)
	if err != nil {
		return reconcile.LogPage{}, err
	}
	if cur.Seen > maxPlatformSeen {
		// More lines in one microsecond than any page returns: not a
		// cursor this search made, and it would ask the store for them all.
		return reconcile.LogPage{}, reconcile.ErrBadCursor
	}
	// The store keeps microseconds, and so do the cursors.
	cur.Time = cur.Time.Truncate(time.Microsecond)
	now := p.now()
	to := q.To
	if to.IsZero() || to.After(now) {
		to = now
	}
	to = to.UTC().Truncate(time.Microsecond)
	from := q.From.UTC().Truncate(time.Microsecond)
	upper := to
	if !cur.Time.IsZero() && !cur.Time.After(to) {
		upper = cur.Time
	} else {
		cur = reconcile.LogCursor{}
	}
	page := reconcile.LogPage{Lines: []reconcile.StoredLogLine{}}
	if upper.Before(from) {
		return page, nil
	}
	ask := limit + cur.Seen
	var rows []platformLogRow
	err = searchStore(ctx, p.platform.client, p.platform.http, "logs", "platform's logs",
		platformLogSQL(src, phrases, from, upper), from, upper.Add(time.Microsecond), ask, &rows)
	if errors.Is(err, errNoStream) {
		return page, nil
	}
	if errors.Is(err, errNoField) {
		return reconcile.LogPage{}, errors.New("openchoreo observability: the logs store doesn't have the fields Serendip's log collector writes; is its configuration Serendip's?")
	}
	if err != nil {
		return reconcile.LogPage{}, fmt.Errorf("openchoreo observability: %w", err)
	}
	lines := make([]line, 0, len(rows))
	for _, r := range rows {
		text, cut := cutLine(r.Log)
		lines = append(lines, line{StoredLogLine: reconcile.StoredLogLine{
			Time: time.UnixMicro(r.Timestamp).UTC(), Instance: src.Instance, Container: src.Container, Line: text,
		}, cut: cut})
	}
	taken := skipSeen(lines, cur)
	if len(taken) > limit {
		taken = taken[:limit]
	}
	for _, l := range taken {
		page.Lines = append(page.Lines, l.StoredLogLine)
		page.Truncated = page.Truncated || l.cut
	}
	if len(rows) >= ask && len(taken) > 0 {
		page.Next = cursorAfter(cur, taken).Encode()
	}
	return page, nil
}

// checkPlatformSource refuses names that aren't plain DNS names, and
// phrases that could end the SQL string they're put in.
func checkPlatformSource(src reconcile.PlatformLogSource, phrases []string) error {
	for _, n := range []string{src.Partition, src.Instance, src.Container} {
		if !dnsLabelRE.MatchString(n) {
			return fmt.Errorf("openchoreo observability: %q isn't a plain name", n)
		}
	}
	for _, ph := range phrases {
		if ph == "" || strings.ContainsAny(ph, `'\`) || strings.ContainsFunc(ph, unicode.IsControl) {
			return fmt.Errorf("openchoreo observability: a phrase can't be empty, or hold a quote, a backslash or a control character")
		}
	}
	return nil
}

// platformLogSQL selects src's lines holding every phrase in [from,
// upper], newest first; lines written in the same microsecond are in
// one order every time, which the cursor's count relies on. Every value
// in it was checked by checkPlatformSource.
func platformLogSQL(src reconcile.PlatformLogSource, phrases []string, from, upper time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, `SELECT _timestamp, log FROM "%s" WHERE _timestamp >= %d AND _timestamp <= %d`+
		` AND kubernetes_namespace_name = '%s' AND kubernetes_pod_name = '%s' AND kubernetes_container_name = '%s'`,
		containerLogsStream, from.UnixMicro(), upper.UnixMicro(), src.Partition, src.Instance, src.Container)
	for _, ph := range phrases {
		fmt.Fprintf(&b, ` AND str_match(log, '%s')`, ph)
	}
	b.WriteString(` ORDER BY _timestamp DESC, log ASC`)
	return b.String()
}
