package longhorn

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// What the package can hold, always after replication (constitution 6).

// LinkSpeeds gives each machine's network speed in Mb/s by its name in the
// cluster, as its agent measured it. One it doesn't know is left out.
type LinkSpeeds func(ctx context.Context) (map[string]int, error)

const (
	// The package's defaults: it leaves this much of each disk to others,
	// and stops placing copies on one with less than this free.
	reservedPercent = 30
	keepFreePercent = 25

	spaceKept = 30 * time.Second

	// Below these a node is under the recommended hardware. A machine sold
	// as 8 GB reports a little less.
	smallMemory = 9 << 30
	fewCPUs     = 4
	slowLink    = 1000
)

// disk is one node's: what it offers for copies in all, and now.
type disk struct{ offers, free int64 }

// afterReplication is how much data two copies of each volume leave room
// for, and the largest single volume that fits. The copies are on different
// nodes, so what the largest disk has beyond all the others is no use.
func afterReplication(sizes []int64) (total, largest int64) {
	s := slices.Clone(sizes)
	slices.Sort(s)
	if len(s) < Copies {
		return 0, 0
	}
	var sum int64
	for _, n := range s {
		sum += n
	}
	return min(sum/Copies, sum-s[len(s)-1]), s[len(s)-2]
}

// Space is what the package can hold, or would if it were installed, and
// what's against running it on these nodes. One read serves for 30 s.
func (i *Installer) Space(ctx context.Context) (reconcile.StorageSpace, error) {
	i.mu.Lock()
	kept, gen := i.space, i.spaceGen
	i.mu.Unlock()
	if !kept.ReadAt.IsZero() && i.now().Sub(kept.ReadAt) < spaceKept {
		kept.Warnings = slices.Clone(kept.Warnings)
		return kept, nil
	}
	nodes, err := i.nodes(ctx)
	if err != nil {
		return reconcile.StorageSpace{}, err
	}
	usable := usableNodes(nodes)
	out := reconcile.StorageSpace{Copies: Copies, ReadAt: i.now().UTC()}
	disks, err := i.installedDisks(ctx, usable)
	if err != nil {
		return reconcile.StorageSpace{}, err
	}
	if disks == nil {
		out.Estimate = true
		disks = map[string]disk{}
		for _, n := range usable {
			d, err := i.nodeDisk(ctx, n.name)
			if err != nil {
				log.Printf("longhorn: read node %s's disk: %v", n.name, err)
				out.Warnings = append(out.Warnings, n.name+": its disk couldn't be read, so it isn't counted")
				continue
			}
			disks[n.name] = d
		}
	}
	var offers, free []int64
	for _, d := range disks {
		offers, free = append(offers, d.offers), append(free, d.free)
	}
	out.UsableBytes, _ = afterReplication(offers)
	out.FreeBytes, out.LargestVolumeBytes = afterReplication(free)
	out.Warnings = append(out.Warnings, i.warnings(ctx, usable)...)
	i.mu.Lock()
	if gen == i.spaceGen { // not installed or removed meanwhile
		i.space = out
	}
	i.mu.Unlock()
	out.Warnings = slices.Clone(out.Warnings)
	return out, nil
}

// forgetSpace makes the next Space read the cluster again.
func (i *Installer) forgetSpace() {
	i.mu.Lock()
	i.space, i.spaceGen = reconcile.StorageSpace{}, i.spaceGen+1
	i.mu.Unlock()
}

// installedDisks are the disks the installed package has on nodes, nil when
// it isn't installed.
func (i *Installer) installedDisks(ctx context.Context, nodes []node) (map[string]disk, error) {
	records, _, err := listOwn(ctx, i.client, apiPath+"/nodes")
	if err != nil {
		return nil, fmt.Errorf("longhorn: list its nodes: %w", err)
	}
	if len(records) == 0 {
		return nil, nil
	}
	out := map[string]disk{}
	for _, r := range records {
		if !slices.ContainsFunc(nodes, func(n node) bool { return n.name == r.Metadata.Name }) {
			continue
		}
		var spec struct {
			AllowScheduling bool `json:"allowScheduling"`
			Disks           map[string]struct {
				AllowScheduling bool  `json:"allowScheduling"`
				Reserved        int64 `json:"storageReserved"`
			} `json:"disks"`
		}
		var st struct {
			Disks map[string]struct {
				Maximum   int64 `json:"storageMaximum"`
				Available int64 `json:"storageAvailable"`
				Scheduled int64 `json:"storageScheduled"`
			} `json:"diskStatus"`
		}
		if err := decode(r, &spec, &st); err != nil {
			return nil, err
		}
		if !spec.AllowScheduling {
			continue
		}
		var sum disk
		for name, d := range spec.Disks {
			s, ok := st.Disks[name]
			if !ok || !d.AllowScheduling {
				continue
			}
			room := max(s.Maximum-d.Reserved, 0)
			sum.offers += room
			sum.free += max(min(room-s.Scheduled, s.Available-s.Maximum*keepFreePercent/100), 0)
		}
		out[r.Metadata.Name] = sum
	}
	return out, nil
}

// nodeDisk is what the package would get of a node's system disk, where it
// keeps its copies.
func (i *Installer) nodeDisk(ctx context.Context, name string) (disk, error) {
	raw, err := i.client.GetRaw(ctx, "/api/v1/nodes/"+name+"/proxy/stats/summary?only_cpu_and_memory=false")
	if err != nil {
		return disk{}, err
	}
	var s struct {
		Node struct {
			FS struct {
				Available int64 `json:"availableBytes"`
				Capacity  int64 `json:"capacityBytes"`
			} `json:"fs"`
		} `json:"node"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return disk{}, fmt.Errorf("decode its stats: %w", err)
	}
	fs := s.Node.FS
	if fs.Capacity == 0 {
		return disk{}, fmt.Errorf("it doesn't report its disk")
	}
	offers := fs.Capacity / 100 * (100 - reservedPercent)
	return disk{offers: offers, free: max(min(offers, fs.Available-fs.Capacity/100*keepFreePercent), 0)}, nil
}

// warnings are what's below the recommended hardware (spec 032 item 16).
func (i *Installer) warnings(ctx context.Context, nodes []node) []string {
	out := []string{"Copies are kept in /var/lib/longhorn: unless that's a disk of its own, they share the node's system disk, and a busy volume slows the cluster"}
	var speeds map[string]int
	if i.links != nil {
		var err error
		if speeds, err = i.links(ctx); err != nil {
			log.Printf("longhorn: read the nodes' link speeds: %v", err)
		}
	}
	for _, n := range nodes {
		var low []string
		if n.memoryBytes > 0 && n.memoryBytes < smallMemory {
			low = append(low, fmt.Sprintf("%.1f GiB of memory (more than 8 GB is recommended)", float64(n.memoryBytes)/(1<<30)))
		}
		if n.cpus > 0 && n.cpus < fewCPUs {
			low = append(low, fmt.Sprintf("%d CPU threads (4 or more are recommended)", n.cpus))
		}
		switch s := speeds[n.name]; {
		case s <= 0:
			low = append(low, "a network link whose speed isn't known (1 Gb/s or more is recommended)")
		case s < slowLink:
			low = append(low, fmt.Sprintf("a %d Mb/s network link (1 Gb/s or more is recommended)", s))
		}
		if len(low) > 0 {
			out = append(out, n.name+" has "+strings.Join(low, ", "))
		}
	}
	return out
}

// quantityText is a capacity as the API writes it: a string or a number.
func quantityText(raw json.RawMessage) string { return strings.Trim(string(raw), `"`) }

func wholeCPUs(raw json.RawMessage) int64 {
	n, _ := strconv.ParseInt(quantityText(raw), 10, 64)
	return n
}

// kibibytes reads a node's memory, which the kubelet reports in Ki; 0 for
// any other form.
func kibibytes(raw json.RawMessage) int64 {
	n, ok := strings.CutSuffix(quantityText(raw), "Ki")
	if !ok {
		return 0
	}
	v, _ := strconv.ParseInt(n, 10, 64)
	return v << 10
}
