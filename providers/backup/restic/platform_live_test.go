package restic

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	liveSpace = "t038-platform"
	livePod   = "/api/v1/namespaces/" + liveSpace + "/pods/service"
)

// Backs up and fills made-up services on a real cluster (spec 038 T006). The
// S3 store is at SERENDIP_PLATFORM_LIVE for the cluster's pods, and at
// 127.0.0.1:3900 for this machine. It works in a namespace of its own, and
// removes it.
//
//	SERENDIP_PLATFORM_LIVE=http://172.22.0.3:3900 SERENDIP_KUBECONFIG=... GARAGE_DEFAULT_ACCESS_KEY=... \
//	GARAGE_DEFAULT_SECRET_KEY=... GARAGE_DEFAULT_BUCKET=... go test ./providers/backup/restic -run Platform_Live -v
func TestPlatform_Live(t *testing.T) {
	endpoint := os.Getenv("SERENDIP_PLATFORM_LIVE")
	if endpoint == "" {
		t.Skip("SERENDIP_PLATFORM_LIVE isn't set")
	}
	cfg, err := kubernetes.LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	l := &live{T: t, c: c, p: testProvider().WithCluster(c), install: strings.ReplaceAll(id.New(), "-", ""), a: reconcile.BackupAccess{Endpoint: endpoint, Bucket: os.Getenv("GARAGE_DEFAULT_BUCKET"),
		Prefix: "t038-" + rand.Text()[:6], Region: "garage", AccessKey: os.Getenv("GARAGE_DEFAULT_ACCESS_KEY"),
		SecretKey: os.Getenv("GARAGE_DEFAULT_SECRET_KEY"), EncryptionKey: rand.Text()}}
	var cancel context.CancelFunc
	l.ctx, cancel = context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()
	l.p.transport = func(*x509.CertPool) *http.Transport {
		return &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:3900")
		}}
	}
	l.services()

	// The mark.
	if got, err := l.p.ReadVaultMark(l.ctx, l.a); err != nil || got != "" {
		t.Fatalf("a vault without a mark = %q, %v", got, err)
	}
	l.must("write the mark", l.p.WriteVaultMark(l.ctx, l.a, l.install))
	if got, err := l.p.ReadVaultMark(l.ctx, l.a); err != nil || got != l.install {
		t.Fatalf("the mark = %q, %v", got, err)
	}
	if _, err := l.p.ListPlatform(l.ctx, l.a, l.install); err == nil {
		t.Fatal("an empty vault has backups")
	} else {
		wantReason(t, err, reconcile.ReasonBackupMissing)
	}

	// A whole backup.
	first := l.run()
	copied := l.services2vault(first)
	if len(l.list()) != 0 {
		t.Fatal("a backup without its host part is listed")
	}
	store := make([]byte, 20<<20)
	_, _ = rand.Read(store)
	sent := map[string][]byte{"store.db": store, "settings.json": []byte(`{"a":"b"}`), "empty": {}}
	l.host(first, sent)
	found := l.list()
	if len(found) != 1 || found[0].ID != first.ID || found[0].About.Counts["Project"] != 3 {
		t.Fatalf("the list = %+v", found)
	}
	l.remove(first.ID)

	// One whose Serendip died before the host part, and Jobs killed at each
	// step. None is listed, and none keeps the next one from working.
	cut := l.run()
	l.services2vault(cut)
	l.remove(cut.ID)
	for _, step := range []string{"waiting", "uploading"} {
		run := l.run()
		l.ready(run)
		part := run.Services[0].Part
		if step == "uploading" {
			if _, err := l.p.CopyPlatformPart(l.ctx, run, part); err != nil {
				t.Fatal(err)
			}
			// Random, so that it all has to be sent.
			l.must("make it long", l.p.partExec(l.ctx, liveSpace, run.ID, part, kubernetes.ExecIO{},
				`dd if=/dev/urandom of=/scratch/state/big bs=1M count=600 2>/dev/null`))
			l.must("upload", l.p.UploadPlatformPart(l.ctx, run, part))
			l.until("it uploads", func() bool {
				o := l.observe(run, part)
				return o.Begun && !o.Ready
			})
		}
		pods, err := c.List(l.ctx, "/api/v1/namespaces/"+liveSpace+"/pods"+platformSelector(run.ID, part))
		if err != nil || len(pods) != 1 {
			t.Fatalf("pods: %v, %v", len(pods), err)
		}
		l.must("kill it", c.Delete(l.ctx, "/api/v1/namespaces/"+liveSpace+"/pods/"+pods[0].Metadata.Name+"?gracePeriodSeconds=0"))
		l.until("it's over", func() bool { return l.observe(run, part).Done })
		o := l.observe(run, part)
		t.Logf("killed while %s: %s: %s", step, o.Reason, o.Message)
		if o.Reason == "" {
			t.Fatal("a killed Job passed")
		}
		l.remove(run.ID)
	}
	if found := l.list(); len(found) != 1 || found[0].ID != first.ID {
		t.Fatalf("after the cut ones, the list = %+v", found)
	}

	// Fetch and fill.
	got := map[string]*buffer{}
	l.must("fetch the host part", l.p.FetchPlatformHost(l.ctx, l.a, l.install, found[0], func(name string) (io.WriteCloser, error) {
		got[name] = &buffer{}
		return got[name], nil
	}))
	for name, want := range sent {
		if got[name] == nil || !got[name].closed || !bytes.Equal(got[name].Bytes(), want) {
			t.Errorf("the host file %s came back different", name)
		}
	}
	before := l.sh(listState)
	l.sh(`rm /s/data/one; echo changed >/s/b/two; echo new >/s/a/leftover; chmod 0777 /s/data/d; mkdir /s/c/olddir`)
	for _, s := range l.run().Services {
		start := time.Now()
		files, err := l.p.FillPlatformPart(l.ctx, l.a, l.install, found[0], s)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(files, copied[s.Part]) {
			t.Errorf("%s was filled with %v, want %v", s.Part, files, copied[s.Part])
		}
		t.Logf("filled %s in %s", s.Part, time.Since(start).Round(100*time.Millisecond))
	}
	if after := l.sh(listState); after != before {
		t.Errorf("the volumes hold\n%s\nwant\n%s", after, before)
	}

	// Another key, then the delete.
	other := l.a
	other.EncryptionKey = "another-key"
	_, err = l.p.ListPlatform(l.ctx, other, l.install)
	wantReason(t, err, reconcile.ReasonWrongKey)
	l.until("it's deleted", func() bool {
		done, err := l.p.ForgetPlatform(l.ctx, l.a, l.install, first.ID)
		l.must("delete the backup", err)
		return done
	})
	if found := l.list(); len(found) != 0 {
		t.Errorf("after the delete, the list = %+v", found)
	}
	for _, kind := range []string{"/apis/batch/v1/jobs", "/api/v1/secrets"} {
		if left, err := c.List(l.ctx, kind+labelled(volumeLabel, l.install)); err != nil || len(left) != 0 {
			t.Errorf("%d left of %s, %v", len(left), kind, err)
		}
	}
}

const listState = `cd /s; find data a b c -exec stat -c '%n %u:%g %a %F' {} \; | sort; find data a b c -type f | sort | xargs sha256sum`

type buffer struct {
	bytes.Buffer
	closed bool
}

func (b *buffer) Close() error { b.closed = true; return nil }

type live struct {
	*testing.T
	ctx     context.Context
	c       *kubernetes.Client
	p       *Provider
	a       reconcile.BackupAccess
	install string
}

func (l *live) must(what string, err error) {
	l.Helper()
	if err != nil {
		l.Fatalf("%s: %v", what, err)
	}
}

func (l *live) until(what string, ok func() bool) {
	l.Helper()
	for start := time.Now(); !ok(); time.Sleep(200 * time.Millisecond) {
		if time.Since(start) > 2*time.Minute {
			l.Fatalf("not reached: %s", what)
		}
	}
}

// services makes the two services' volumes, and a pod that has them all
// mounted, as a running service would.
func (l *live) services() {
	apply := func(path, api, kind, name, ns string, spec any) {
		l.Helper()
		b, _ := json.Marshal(spec)
		_, err := l.c.Apply(l.ctx, path, kubernetes.Object{APIVersion: api, Kind: kind, Metadata: kubernetes.ObjectMeta{Name: name, Namespace: ns}, Spec: b}, kubernetes.FieldManager)
		l.must("make "+name, err)
	}
	apply("/api/v1/namespaces/"+liveSpace, "v1", "Namespace", liveSpace, "", object{})
	l.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := l.c.Delete(ctx, "/api/v1/namespaces/"+liveSpace); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			l.Error(err)
		}
		// What a failed run left in the shared namespace.
		for _, all := range []string{"/apis/batch/v1/jobs", "/api/v1/secrets"} {
			left, err := l.c.List(ctx, all+labelled(volumeLabel, l.install))
			if err != nil {
				l.Error(err)
			}
			for _, o := range left {
				in := secretsPath
				if strings.HasSuffix(all, "jobs") {
					in = jobsPath
				}
				_ = l.c.Delete(ctx, in(o.Metadata.Namespace)+"/"+o.Metadata.Name+"?propagationPolicy=Background")
			}
		}
	})
	var mounts, volumes []object
	for _, v := range []string{"data", "a", "b", "c"} {
		apply("/api/v1/namespaces/"+liveSpace+"/persistentvolumeclaims/"+v, "v1", "PersistentVolumeClaim", v, liveSpace,
			object{"accessModes": []string{"ReadWriteOnce"}, "resources": object{"requests": object{"storage": "1Gi"}}})
		mounts = append(mounts, object{"name": v, "mountPath": "/s/" + v})
		volumes = append(volumes, object{"name": v, "persistentVolumeClaim": object{"claimName": v}})
	}
	apply(livePod, "v1", "Pod", "service", liveSpace, object{"volumes": volumes, "terminationGracePeriodSeconds": 0,
		"containers": []object{{"name": "s", "image": image, "command": []string{"sleep", "3600"}, "volumeMounts": mounts}}})
	l.until("the service runs", func() bool {
		o, err := l.c.Get(l.ctx, livePod)
		return err == nil && strings.Contains(string(o.Status), `"ready":true`)
	})
	l.sh(`umask 077; echo 1 >/s/data/one; mkdir /s/data/d; head -c 5000000 /dev/urandom >/s/data/d/big; ln -s one /s/data/link
for v in a b c; do echo $v >/s/$v/two; done; : >/s/c/none; chown -R 100:1000 /s/data; chown -R 10001:10001 /s/a /s/b; chmod 0400 /s/data/one; chmod 0770 /s/a`)
}

func (l *live) sh(script string) string {
	l.Helper()
	out, err := l.c.Exec(l.ctx, liveSpace, "service", "s", []string{"sh", "-c", script})
	l.must("run a script in the service", err)
	return string(out)
}

func (l *live) run() reconcile.PlatformRun {
	v := func(names ...string) (out []reconcile.StateVolume) {
		for _, n := range names {
			out = append(out, reconcile.StateVolume{Name: n, Partition: liveSpace, Claim: n})
		}
		return out
	}
	return reconcile.PlatformRun{ID: id.New(), Install: l.install, Limit: 5 * time.Minute, Services: []reconcile.PlatformService{
		{Part: resource.PartSecrets, Volumes: v("data")}, {Part: resource.PartIdentity, Volumes: v("a", "b", "c")}}}
}

func (l *live) observe(run reconcile.PlatformRun, part resource.PlatformPart) reconcile.PlatformObservation {
	l.Helper()
	o, err := l.p.ObservePlatformPart(l.ctx, run, part)
	l.must("observe "+string(part), err)
	return o
}

func (l *live) ready(run reconcile.PlatformRun) {
	l.Helper()
	start := time.Now()
	l.until("every part is ready", func() bool {
		l.must("prepare", l.p.PreparePlatform(l.ctx, l.a, run))
		ready := true
		for _, part := range resource.PlatformParts() {
			o := l.observe(run, part)
			if o.Done {
				l.Fatalf("%s: %+v", part, o)
			}
			ready = ready && o.Ready
		}
		return ready
	})
	l.Logf("ready in %s", time.Since(start).Round(100*time.Millisecond))
}

func (l *live) upload(run reconcile.PlatformRun, part resource.PlatformPart) string {
	l.Helper()
	l.must("upload", l.p.UploadPlatformPart(l.ctx, run, part))
	l.must("upload again", l.p.UploadPlatformPart(l.ctx, run, part))
	l.until(string(part)+" is uploaded", func() bool { return l.observe(run, part).Done })
	o := l.observe(run, part)
	if o.Reason != "" || !sumRE.MatchString(o.Snapshot) {
		l.Fatalf("%s: %+v", part, o)
	}
	return o.Snapshot
}

// services2vault does all but the host part.
func (l *live) services2vault(run reconcile.PlatformRun) map[resource.PlatformPart]reconcile.PlatformFiles {
	l.Helper()
	l.ready(run)
	if err := l.p.UploadPlatformPart(l.ctx, run, resource.PartSecrets); err == nil {
		l.Fatal("an upload started with nothing copied")
	}
	start := time.Now()
	copied := map[resource.PlatformPart]reconcile.PlatformFiles{}
	for _, s := range run.Services {
		files, err := l.p.CopyPlatformPart(l.ctx, run, s.Part)
		l.must("copy", err)
		copied[s.Part] = files
	}
	l.Logf("copied in %s: %d and %d files", time.Since(start).Round(100*time.Millisecond), len(copied[resource.PartSecrets]), len(copied[resource.PartIdentity]))
	parts[run.ID] = map[resource.PlatformPart]string{}
	for _, s := range run.Services {
		parts[run.ID][s.Part] = l.upload(run, s.Part)
	}
	return copied
}

// parts are each run's snapshots.
var parts = map[string]map[resource.PlatformPart]string{}

func (l *live) host(run reconcile.PlatformRun, files map[string][]byte) {
	l.Helper()
	var send []reconcile.PlatformFile
	for name, b := range files {
		sum := sha256.Sum256(b)
		send = append(send, reconcile.PlatformFile{Name: name, Private: name != "store.db", SizeBytes: int64(len(b)), SHA256: hex.EncodeToString(sum[:]),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }})
	}
	about := reconcile.PlatformAbout{CopiedAt: time.Now().UTC(), Parts: parts[run.ID], Counts: map[string]int{"Project": 3}}
	l.must("send the host part", l.p.SendPlatformHost(l.ctx, run, about, send))
	l.upload(run, resource.PartHost)
}

func (l *live) list() []reconcile.FoundPlatformBackup {
	l.Helper()
	start := time.Now()
	found, err := l.p.ListPlatform(l.ctx, l.a, l.install)
	l.must("list", err)
	l.Logf("listed %d in %s", len(found), time.Since(start).Round(100*time.Millisecond))
	return found
}

func (l *live) remove(id string) {
	l.Helper()
	l.until("the Jobs are gone", func() bool {
		gone, err := l.p.RemovePlatform(l.ctx, id)
		l.must("remove "+cmp.Or(id, "nothing"), err)
		return gone
	})
}
