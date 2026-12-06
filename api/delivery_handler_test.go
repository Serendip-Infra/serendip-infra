package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030 T019: the delivery routes (plan decisions 17–19; criteria 28
// and 29, and T016's "not counted").

var march = time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)

const deliveryMarch = "from=2026-03-01&to=2026-03-31"

// seedDelivery opens one record, every time set, under its own Deployment
// so nothing supersedes it.
func seedDelivery(t *testing.T, w *authzWorld, r store.DeliveryRecord) store.DeliveryRecord {
	t.Helper()
	if r.Deployment == "" {
		r.Deployment = "dep-" + r.ID
	}
	if r.Source == "" {
		r.Source = delivery.SourceLive
	}
	r.Via = delivery.ViaWrite
	var out store.DeliveryRecord
	if err := sqlite.NewDB(w.db).Atomically(context.Background(), func(tx store.Tx) error {
		var err error
		out, err = sqlite.NewDeliveries(w.db).OpenIn(context.Background(), tx, r)
		return err
	}); err != nil {
		t.Fatalf("open %s: %v", r.ID, err)
	}
	return out
}

func appRecord(w *authzWorld, id string, kind delivery.Kind, at time.Time) store.DeliveryRecord {
	return store.DeliveryRecord{
		Record: delivery.Record{ID: id, Component: w.id["web"], Environment: w.id["prod"], Release: "rel-" + id,
			Kind: kind, RequestedAt: at},
		ApplicationID: w.id["app"], ProjectID: w.id["projA"],
	}
}

// deliveryWorld is the insights world with projA's pipeline dev → prod,
// so prod is its default Environment, and four records of app in prod:
// one rebuilt from the audit log, a built release, an image release and a
// rollback.
func deliveryWorld(t *testing.T) *authzWorld {
	t.Helper()
	w := insightsWorld(t)
	ctx := context.Background()
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](w.db, resource.KindProject)
	p, err := projects.Get(ctx, w.id["projA"])
	if err != nil {
		t.Fatal(err)
	}
	p.Spec.Pipeline = resource.Pipeline{Paths: []resource.PromotionPath{{From: w.id["dev"], To: []string{w.id["prod"]}}}}
	if _, err := projects.Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	audit := appRecord(w, "audit-1", delivery.KindNewRelease, march)
	audit.Source = delivery.SourceAudit
	seedDelivery(t, w, audit)
	// A Build of web, which projA's readers may read, and one of a
	// Component in projB, which they may not.
	w.id["b-web"] = mkBuild(t, w, "b-web", w.id["web"])
	appB := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
	cB, err := appB.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "bweb",
		OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: w.id["appB"]}}}})
	if err != nil {
		t.Fatal(err)
	}
	w.id["b-other"] = mkBuild(t, w, "b-other", cB.Metadata.ID)
	built := appRecord(w, "d-built", delivery.KindNewRelease, march.Add(24*time.Hour))
	built.Build, built.CommittedAt, built.ReadyAt = w.id["b-web"], march.Add(23*time.Hour), march.Add(24*time.Hour+time.Minute)
	seedDelivery(t, w, built)
	// RP-155: a record filed under a Project its Application had just left
	// still follows the Application.
	image := appRecord(w, "d-image", delivery.KindNewRelease, march.Add(48*time.Hour))
	image.ReadyAt, image.ProjectID, image.Build = march.Add(48*time.Hour+time.Minute), w.id["projB"], w.id["b-other"]
	seedDelivery(t, w, image)
	back := appRecord(w, "d-back", delivery.KindRollback, march.Add(72*time.Hour))
	back.ReadyAt = march.Add(72*time.Hour + time.Minute)
	seedDelivery(t, w, back)
	return w
}

func mkBuild(t *testing.T, w *authzWorld, name, component string) string {
	t.Helper()
	b, err := sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](w.db, resource.KindBuild).Create(context.Background(),
		resource.Build{Metadata: resource.Metadata{Name: name, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: component}}}})
	if err != nil {
		t.Fatal(err)
	}
	return b.Metadata.ID
}

func getJSON(t *testing.T, w *authzWorld, token, path string) map[string]any {
	t.Helper()
	got := w.do(token, http.MethodGet, path, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("GET %s as %s: %d %s", path, token, got.Code, got.Body)
	}
	var m map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func limitations(app map[string]any) map[string]string {
	out := map[string]string{}
	for _, l := range app["limitations"].([]any) {
		m := l.(map[string]any)
		out[m["code"].(string)] = m["text"].(string)
	}
	return out
}

// Criterion 28: every answer lists the Environment and whether it was
// chosen or defaulted, that it may not be production, no hotfix detection
// or rework rate, the interventions-only fail rate, the count without a
// commit time, and from when the metrics are complete. A Project's
// answer shows its Applications separately, with no blended figure.
func TestDeliveryInsights_Limitations(t *testing.T) {
	w := deliveryWorld(t)
	path := "/v1/insights/delivery?application=" + w.id["app"] + "&" + deliveryMarch

	m := getJSON(t, w, "tok-member", path)
	env := m["environment"].(map[string]any)
	if env["id"] != w.id["prod"] || env["name"] != "prod" || env["chosen"] != false {
		t.Fatalf("environment = %v, want prod, defaulted", env)
	}
	apps := m["applications"].([]any)
	if len(apps) != 1 {
		t.Fatalf("applications = %v", apps)
	}
	app := apps[0].(map[string]any)
	lim := limitations(app)
	for _, code := range []string{"environment", "notProduction", "noHotfix", "interventionsOnly", "withoutCommit", "completeFrom", "perApplication"} {
		if lim[code] == "" {
			t.Errorf("no %q limitation in %v", code, lim)
		}
	}
	if !strings.Contains(lim["environment"], "prod") || !strings.Contains(lim["environment"], "defaulted") {
		t.Errorf("environment limitation = %q", lim["environment"])
	}
	if !strings.HasPrefix(lim["withoutCommit"], "1 ") {
		t.Errorf("withoutCommit = %q, want the image release's 1", lim["withoutCommit"])
	}
	if !strings.Contains(lim["completeFrom"], "2026-03-03T00:00:00Z") {
		t.Errorf("completeFrom = %q, want the first live record's time", lim["completeFrom"])
	}
	// Two counted deploys reached Ready on two days; the rollback and the
	// rebuilt record aren't counted.
	freq := app["deploymentFrequency"].(map[string]any)
	if freq["deploymentDays"] != 2.0 {
		t.Errorf("deployment days = %v", freq["deploymentDays"])
	}
	lead := app["leadTime"].(map[string]any)
	if lead["count"] != 1.0 || lead["valuesSeconds"].([]any)[0] != 3660.0 || len(lead["withoutCommit"].([]any)) != 1 {
		t.Errorf("lead time = %v", lead)
	}
	if app["changeFailRate"].(map[string]any)["label"] != delivery.ChangeFailLabel {
		t.Errorf("change fail rate label = %v", app["changeFailRate"])
	}
	// Criterion 29 for Builds: web's is linked, another Project's isn't.
	builds := map[string]any{}
	for _, r := range app["records"].([]any) {
		rec := r.(map[string]any)
		builds[rec["id"].(string)] = rec["build"]
	}
	if b, ok := builds["d-built"].(map[string]any); !ok || b["link"] != "/v1/builds/"+w.id["b-web"] {
		t.Errorf("d-built's Build = %v, want linked", builds["d-built"])
	}
	if _, listed := builds["d-image"]; !listed || builds["d-image"] != nil {
		t.Errorf("d-image (stored under projB, RP-155): listed %v, Build %v; want listed, Build withheld", listed, builds["d-image"])
	}
	if b := getJSON(t, w, "tok-reader", path)["applications"].([]any)[0].(map[string]any)["records"].([]any); len(b) != 4 {
		t.Errorf("a reader at / sees %d records, want 4", len(b))
	} else {
		for _, r := range b {
			if rec := r.(map[string]any); rec["id"] == "d-image" && rec["build"] == nil {
				t.Error("a reader at / can't see the other Project's Build")
			}
		}
	}

	chosen := getJSON(t, w, "tok-member", path+"&environment="+w.id["prod"])
	if c := chosen["environment"].(map[string]any)["chosen"]; c != true {
		t.Errorf("named environment: chosen = %v", c)
	}
	if l := limitations(chosen["applications"].([]any)[0].(map[string]any)); !strings.Contains(l["environment"], "chosen") {
		t.Errorf("environment limitation = %q", l["environment"])
	}

	// A Project: one entry per Application, each with its limitations,
	// and nothing summed across them.
	proj := getJSON(t, w, "tok-member", "/v1/insights/delivery?project="+w.id["projA"]+"&"+deliveryMarch)
	for k := range proj {
		if k != "scope" && k != "from" && k != "to" && k != "environment" && k != "applications" {
			t.Errorf("a Project's answer has %q: no blended figure", k)
		}
	}
	names := map[string]bool{}
	for _, a := range proj["applications"].([]any) {
		a := a.(map[string]any)
		names[a["application"].(map[string]any)["name"].(string)] = true
		if len(limitations(a)) == 0 {
			t.Errorf("%v has no limitations", a["application"])
		}
	}
	if !names["app"] || !names["devapp"] || len(names) != 2 {
		t.Errorf("the Project's Applications = %v", names)
	}
}

// T016's "not counted" and criterion 30: rebuilt records are listed with
// no ready time and marked not counted; a rollback is listed beside the
// counted deploys.
func TestDeliveries_ListMarksWhatIsNotCounted(t *testing.T) {
	w := deliveryWorld(t)
	m := getJSON(t, w, "tok-member", "/v1/deliveries?application="+w.id["app"]+"&environment="+w.id["prod"]+"&"+deliveryMarch)
	recs := m["records"].([]any)
	if len(recs) != 4 {
		t.Fatalf("records = %d, want 4", len(recs))
	}
	got := map[string]map[string]any{}
	for _, r := range recs {
		got[r.(map[string]any)["id"].(string)] = r.(map[string]any)
	}
	if a := got["audit-1"]; a["counted"] != false || !strings.Contains(a["notCounted"].(string), "audit log") || a["readyAt"] != nil || a["outcome"] != "unknown" {
		t.Errorf("rebuilt record = %v", a)
	}
	if b := got["d-back"]; b["counted"] != false || !strings.Contains(b["notCounted"].(string), "rollback") {
		t.Errorf("rollback = %v", b)
	}
	if d := got["d-built"]; d["counted"] != true || d["outcome"] != "ready" || d["component"].(map[string]any)["name"] != "web" {
		t.Errorf("counted record = %v", d)
	}
	codes := map[string]bool{}
	for _, l := range m["limitations"].([]any) {
		codes[l.(map[string]any)["code"].(string)] = true
	}
	if !codes["completeFrom"] || !codes["counted"] {
		t.Errorf("limitations = %v", codes)
	}
	// The period filters by requestedAt.
	if n := len(getJSON(t, w, "tok-member", "/v1/deliveries?application="+w.id["app"]+"&from=2026-03-04&to=2026-03-31")["records"].([]any)); n != 2 {
		t.Errorf("from 03-04: %d records, want 2", n)
	}
}

// Criterion 29: an Incident the caller can't read (a platform Incident,
// for a Project's reader) is neither shown nor counted; a reader at "/"
// sees both.
func TestDeliveryInsights_UnreadableIncidentsAreLeftOut(t *testing.T) {
	w := deliveryWorld(t)
	incs := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](w.db, resource.KindIncident)
	affected := []resource.Scope{{Kind: resource.KindApplication, ID: w.id["app"]}, {Kind: resource.KindEnvironment, ID: w.id["prod"]}}
	mk := func(name string, number int64, owners []resource.OwnerRef, opened time.Time, resolved *time.Time) string {
		inc, err := incs.Create(context.Background(), resource.Incident{
			Metadata: resource.Metadata{Name: name, OwnerRefs: owners},
			Spec:     resource.IncidentSpec{Title: name, Severity: resource.IncidentMedium, Status: resource.IncidentActive},
			Status:   resource.IncidentStatus{Number: number, OpenedAt: opened, ResolvedAt: resolved, Affected: affected},
		})
		if err != nil {
			t.Fatal(err)
		}
		return inc.Metadata.ID
	}
	// Both open while d-built's release ran, so both are its context.
	resolved := march.Add(26 * time.Hour)
	own := mk("project-incident", 1, []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projA"]}}, march.Add(25*time.Hour), &resolved)
	platform := mk("platform-incident", 2, nil, march.Add(25*time.Hour), nil)
	// An Incident of another Environment is no one's here.
	other := []resource.Scope{{Kind: resource.KindApplication, ID: w.id["app"]}, {Kind: resource.KindEnvironment, ID: w.id["dev"]}}
	inc, err := incs.Create(context.Background(), resource.Incident{
		Metadata: resource.Metadata{Name: "dev-incident", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projA"]}}},
		Spec:     resource.IncidentSpec{Title: "dev", Severity: resource.IncidentLow, Status: resource.IncidentActive},
		Status:   resource.IncidentStatus{Number: 3, OpenedAt: march.Add(25 * time.Hour), Affected: other},
	})
	if err != nil {
		t.Fatal(err)
	}
	devInc := inc.Metadata.ID

	path := "/v1/insights/delivery?application=" + w.id["app"] + "&" + deliveryMarch
	ids := func(v any) []string {
		var out []string
		for _, x := range v.([]any) {
			out = append(out, x.(string))
		}
		return out
	}
	check := func(token string, want ...string) {
		t.Helper()
		app := getJSON(t, w, token, path)["applications"].([]any)[0].(map[string]any)
		res := app["incidentResolution"].(map[string]any)
		seen := append(ids(res["resolved"]), ids(res["open"])...)
		var links []string
		for _, l := range app["incidents"].([]any) {
			links = append(links, l.(map[string]any)["id"].(string))
		}
		ctx := ids(app["context"].(map[string]any)["deploys"].(map[string]any)["d-built"])
		for _, got := range [][]string{seen, links, ctx} {
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("%s: incidents %v, want %v (not %s)", token, got, want, devInc)
			}
		}
	}
	check("tok-member", own)
	check("tok-reader", own, platform)
}

func TestDeliveryRoutes_Refusals(t *testing.T) {
	w := deliveryWorld(t)
	app, appB := w.id["app"], w.id["appB"]
	envB, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](w.db, resource.KindEnvironment).Create(context.Background(),
		resource.Environment{Metadata: resource.Metadata{Name: "envB", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projB"]}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, token, path string
		want              int
	}{
		{"another Project's Application", "tok-member", "/v1/insights/delivery?application=" + appB, http.StatusForbidden},
		{"another Project", "tok-member", "/v1/insights/delivery?project=" + w.id["projB"], http.StatusForbidden},
		{"another Project's records", "tok-member", "/v1/deliveries?application=" + appB, http.StatusForbidden},
		{"nobody", "tok-nobody", "/v1/deliveries?application=" + app, http.StatusForbidden},
		// A malformed scope is decided at "/": 403 for a Project reader,
		// 400 for a reader at "/".
		{"no scope, Project reader", "tok-member", "/v1/insights/delivery", http.StatusForbidden},
		{"no scope", "tok-reader", "/v1/insights/delivery", http.StatusBadRequest},
		{"both scopes", "tok-reader", "/v1/insights/delivery?application=" + app + "&project=" + w.id["projA"], http.StatusBadRequest},
		{"unknown Environment", "tok-reader", "/v1/insights/delivery?application=" + app + "&environment=nope", http.StatusBadRequest},
		{"another Project's Environment", "tok-reader", "/v1/insights/delivery?application=" + app + "&environment=" + envB.Metadata.ID, http.StatusBadRequest},
		{"bad from", "tok-reader", "/v1/insights/delivery?application=" + app + "&from=March", http.StatusBadRequest},
		{"to before from", "tok-reader", "/v1/insights/delivery?application=" + app + "&from=2026-03-02&to=2026-03-01", http.StatusBadRequest},
		{"over 400 days", "tok-reader", "/v1/insights/delivery?application=" + app + "&from=2024-01-01&to=2026-01-01", http.StatusBadRequest},
		{"from in the future", "tok-reader", "/v1/insights/delivery?application=" + app + "&from=2999-01-01&to=2999-01-02", http.StatusBadRequest},
		{"unknown Application", "tok-reader", "/v1/insights/delivery?application=nope", http.StatusNotFound},
		{"unknown Project", "tok-reader", "/v1/insights/delivery?project=nope", http.StatusNotFound},
		{"records: no Application", "tok-reader", "/v1/deliveries", http.StatusBadRequest},
		{"records: a Project", "tok-reader", "/v1/deliveries?project=" + w.id["projA"], http.StatusBadRequest},
		{"records: unknown Environment", "tok-reader", "/v1/deliveries?application=" + app + "&environment=nope", http.StatusBadRequest},
		{"records: unknown Application", "tok-reader", "/v1/deliveries?application=nope", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) { w.expect(tc.token, http.MethodGet, tc.path, nil, tc.want) })
	}
	// Without a pipeline, a Project of two Environments needs one named.
	w2 := insightsWorld(t)
	w2.expect("tok-reader", http.MethodGet, "/v1/insights/delivery?application="+w2.id["app"], nil, http.StatusBadRequest)
	getJSON(t, w2, "tok-reader", "/v1/insights/delivery?application="+w2.id["app"]+"&environment="+w2.id["dev"])
}

// A deploy requested the day before the period and Ready inside it counts
// in the period's deployment days and lead time.
func TestDeliveryInsights_ReadyInsideFromBefore(t *testing.T) {
	w := deliveryWorld(t)
	early := appRecord(w, "d-early", delivery.KindNewRelease, march.Add(-25*time.Hour))
	early.ReadyAt, early.CommittedAt = march.Add(-23*time.Hour), march.Add(-26*time.Hour)
	seedDelivery(t, w, early)
	app := getJSON(t, w, "tok-member", "/v1/insights/delivery?application="+w.id["app"]+"&from=2026-03-01&to=2026-03-01")["applications"].([]any)[0].(map[string]any)
	freq, lead := app["deploymentFrequency"].(map[string]any), app["leadTime"].(map[string]any)
	if freq["deploymentDays"] != 1.0 || lead["count"] != 1.0 || lead["valuesSeconds"].([]any)[0] != 3.0*3600 {
		t.Errorf("frequency %v, lead %v; want d-early counted", freq, lead)
	}
}

// A reader of the Application alone isn't told the Environment's name.
func TestDeliveryInsights_EnvironmentNameNeedsRead(t *testing.T) {
	w := deliveryWorld(t)
	w.grant("tok-mixed", policy.ReaderRoleID, "app")
	env := getJSON(t, w, "tok-mixed", "/v1/insights/delivery?application="+w.id["app"]+"&"+deliveryMarch)["environment"].(map[string]any)
	if env["id"] != w.id["prod"] || env["name"] != w.id["prod"] {
		t.Errorf("environment = %v, want its ID as its name", env)
	}
}

// T021: an Application's reader isn't shown the Environments of records,
// nor why no default Environment could be chosen (criterion 29).
func TestDeliveryRoutes_ApplicationReaderSeesNoEnvironment(t *testing.T) {
	w := deliveryWorld(t)
	w.grant("tok-mixed", policy.ReaderRoleID, "app")
	path := "/v1/deliveries?application=" + w.id["app"] + "&" + deliveryMarch
	for token, want := range map[string]bool{"tok-mixed": false, "tok-member": true} {
		recs := getJSON(t, w, token, path)["records"].([]any)
		if len(recs) == 0 {
			t.Fatalf("%s: no records", token)
		}
		for _, r := range recs {
			_, has := r.(map[string]any)["environment"]
			if has != want {
				t.Errorf("%s: record %v: environment shown = %v, want %v", token, r, has, want)
			}
		}
	}

	// Naming an Environment: the Application's reader gets one answer for
	// one that isn't the Project's and one they may not read.
	var msgs []string
	for _, env := range []string{"nope", w.id["dev"]} {
		got := w.do("tok-mixed", http.MethodGet, "/v1/deliveries?application="+w.id["app"]+"&environment="+env, nil)
		if got.Code != http.StatusBadRequest {
			t.Fatalf("environment %s: %d %s", env, got.Code, got.Body)
		}
		var p map[string]any
		_ = json.Unmarshal(got.Body.Bytes(), &p)
		msgs = append(msgs, strings.ReplaceAll(p["detail"].(string), env, "X"))
	}
	if msgs[0] != msgs[1] {
		t.Errorf("the answers differ: %q, %q", msgs[0], msgs[1])
	}

	// Without a pipeline, a Project of two Environments needs one named:
	// its reader is told why, the Application's reader isn't.
	w2 := insightsWorld(t)
	w2.grant("tok-mixed", policy.ReaderRoleID, "app")
	q := "/v1/insights/delivery?application=" + w2.id["app"]
	for token, why := range map[string]bool{"tok-mixed": false, "tok-reader": true} {
		got := w2.do(token, http.MethodGet, q, nil)
		if got.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", token, got.Code, got.Body)
		}
		if told := strings.Contains(got.Body.String(), "2 Environments"); told != why {
			t.Errorf("%s: told the Environment count = %v: %s", token, told, got.Body)
		}
	}
}

// T021: the records route reads one more than it lists, and says it cut.
func TestDeliveryRecords_Truncated(t *testing.T) {
	w := deliveryWorld(t)
	ctx := context.Background()
	if err := sqlite.NewDB(w.db).Atomically(ctx, func(tx store.Tx) error {
		for i := range 1001 {
			r := appRecord(w, fmt.Sprintf("bulk-%04d", i), delivery.KindNewRelease, march.Add(time.Duration(i)*time.Minute))
			r.Deployment, r.Source, r.Via = "dep-"+r.ID, delivery.SourceLive, delivery.ViaWrite
			if _, err := sqlite.NewDeliveries(w.db).OpenIn(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m := getJSON(t, w, "tok-member", "/v1/deliveries?application="+w.id["app"]+"&"+deliveryMarch)
	if n := len(m["records"].([]any)); n != 1000 || m["truncated"] != true {
		t.Fatalf("records %d, truncated %v", n, m["truncated"])
	}
	codes := map[string]bool{}
	for _, l := range m["limitations"].([]any) {
		codes[l.(map[string]any)["code"].(string)] = true
	}
	// The rebuilt record comes first, so from when it's complete is known.
	if !codes["truncated"] || !codes["completeFrom"] {
		t.Errorf("limitations = %v", m["limitations"])
	}

	// When every record read was rebuilt, the live ones lie past the cut:
	// no "complete from" is claimed.
	w2 := deliveryWorld(t)
	if err := sqlite.NewDB(w2.db).Atomically(ctx, func(tx store.Tx) error {
		for i := range 1001 {
			r := appRecord(w2, fmt.Sprintf("old-%04d", i), delivery.KindNewRelease, march.Add(time.Duration(i)*time.Second))
			r.Deployment, r.Source, r.Via = "dep-"+r.ID, delivery.SourceAudit, delivery.ViaWrite
			if _, err := sqlite.NewDeliveries(w2.db).OpenIn(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m = getJSON(t, w2, "tok-member", "/v1/deliveries?application="+w2.id["app"]+"&"+deliveryMarch)
	for _, l := range m["limitations"].([]any) {
		if l.(map[string]any)["code"] == "completeFrom" {
			t.Errorf("all rebuilt: limitations = %v", m["limitations"])
		}
	}
	if m["truncated"] != true {
		t.Errorf("all rebuilt: not truncated")
	}
}
