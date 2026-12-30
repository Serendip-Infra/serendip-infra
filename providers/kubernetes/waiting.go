package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// WaitingFor says what holds up the pods in namespaces, in words for a
// person: a machine that's off, one with no room, an image that can't be
// fetched, a program that keeps stopping. It's "" when nothing does, as for
// pods that are only starting.
func WaitingFor(ctx context.Context, c *Client, namespaces ...string) (string, error) {
	var stuck []string
	var off map[string]bool
	for _, ns := range namespaces {
		pods, err := c.List(ctx, "/api/v1/namespaces/"+url.PathEscape(ns)+"/pods")
		if err != nil {
			return "", fmt.Errorf("list the pods in %s: %w", ns, err)
		}
		for _, pod := range pods {
			var spec struct {
				NodeName string `json:"nodeName"`
			}
			var st podWaits
			if json.Unmarshal(pod.Spec, &spec) != nil || len(pod.Status) > 0 && json.Unmarshal(pod.Status, &st) != nil {
				continue
			}
			if st.Phase == "Succeeded" || st.Phase == "Failed" || st.is("Ready", "True") {
				continue
			}
			if spec.NodeName != "" && off == nil {
				if off, err = machinesOff(ctx, c); err != nil {
					return "", err
				}
			}
			why := st.why()
			if off[spec.NodeName] {
				why = "machine " + spec.NodeName + " is off or can't be reached"
			}
			if why != "" && !slices.Contains(stuck, why) {
				stuck = append(stuck, why)
			}
		}
	}
	slices.Sort(stuck)
	if len(stuck) > 3 {
		stuck = append(stuck[:3], fmt.Sprintf("%d more", len(stuck)-3))
	}
	return strings.Join(stuck, "; "), nil
}

type podWaits struct {
	Phase      string `json:"phase"`
	Conditions []struct {
		Type    string `json:"type"`
		Status  string `json:"status"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	} `json:"conditions"`
	Init       []containerWait `json:"initContainerStatuses"`
	Containers []containerWait `json:"containerStatuses"`
}

type containerWait struct {
	Image string `json:"image"`
	State struct {
		Waiting *struct {
			Reason string `json:"reason"`
		} `json:"waiting"`
	} `json:"state"`
}

func (s podWaits) is(typ, status string) bool {
	for _, c := range s.Conditions {
		if c.Type == typ {
			return c.Status == status
		}
	}
	return false
}

func (s podWaits) why() string {
	for _, c := range s.Conditions {
		if c.Type == "PodScheduled" && c.Status == "False" && c.Reason == "Unschedulable" {
			// Also a volume that isn't there yet, or machines that take
			// no new work.
			if strings.Contains(c.Message, "Insufficient ") {
				return "no machine has room for all of it"
			}
			return "a part of it can't be placed on any machine yet"
		}
	}
	for _, c := range append(slices.Clone(s.Init), s.Containers...) {
		if c.State.Waiting == nil {
			continue
		}
		switch c.State.Waiting.Reason {
		case "ImagePullBackOff", "ErrImagePull":
			return "the image " + c.Image + " can't be fetched"
		case "CrashLoopBackOff":
			return "a program in it keeps stopping (" + c.Image + ")"
		}
	}
	return ""
}

// machinesOff are the nodes that aren't Ready.
func machinesOff(ctx context.Context, c *Client) (map[string]bool, error) {
	nodes, err := c.List(ctx, "/api/v1/nodes")
	if err != nil {
		return nil, fmt.Errorf("list the machines: %w", err)
	}
	off := map[string]bool{}
	for _, n := range nodes {
		var st podWaits // its conditions have a pod's shape
		if json.Unmarshal(n.Status, &st) == nil && !st.is("Ready", "True") {
			off[n.Metadata.Name] = true
		}
	}
	return off, nil
}
