package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"time"
)

type APFSVolume struct {
	DeviceIdentifier string   `json:"DeviceIdentifier"`
	Roles            []string `json:"Roles"`
	CapacityInUse    *uint64  `json:"CapacityInUse"`
}

type APFSContainer struct {
	ContainerReference string       `json:"ContainerReference"`
	CapacityCeiling    *uint64      `json:"CapacityCeiling"`
	CapacityFree       *uint64      `json:"CapacityFree"`
	CapacityUsed       *uint64      `json:"capacity_used_bytes"`
	Volumes            []APFSVolume `json:"Volumes"`
}

type APFSReport struct {
	State          State           `json:"state"`
	DataContainer  string          `json:"data_container,omitempty"`
	Containers     []APFSContainer `json:"containers,omitempty"`
	PurgeableBytes *uint64         `json:"purgeable_bytes"`
	Notes          []string        `json:"notes,omitempty"`
}

func parseAPFS(list, info []byte) APFSReport {
	r := APFSReport{State: Unknown}
	var doc struct{ Containers []APFSContainer }
	if err := json.Unmarshal(list, &doc); err != nil || len(doc.Containers) == 0 {
		r.Notes = []string{"APFS container data missing or invalid"}
		return r
	}
	r.Containers = doc.Containers
	r.State = Complete
	var data struct{ APFSContainerReference string }
	if err := json.Unmarshal(info, &data); err != nil || data.APFSContainerReference == "" {
		r.State = Partial
		r.Notes = append(r.Notes, "Data volume container reference unavailable")
	}
	matched := false
	for i := range r.Containers {
		c := &r.Containers[i]
		if c.ContainerReference == data.APFSContainerReference && c.ContainerReference != "" {
			r.DataContainer = c.ContainerReference
			matched = true
		}
		if c.CapacityCeiling == nil || c.CapacityFree == nil || (c.CapacityCeiling != nil && c.CapacityFree != nil && *c.CapacityFree > *c.CapacityCeiling) {
			r.State = Partial
			r.Notes = append(r.Notes, "container capacity unavailable or inconsistent: "+c.ContainerReference)
		} else {
			used := *c.CapacityCeiling - *c.CapacityFree
			c.CapacityUsed = &used
		}
		for _, v := range c.Volumes {
			if v.CapacityInUse == nil {
				r.State = Partial
				r.Notes = append(r.Notes, "volume consumption unavailable: "+v.DeviceIdentifier)
			}
		}
	}
	if !matched {
		r.State = Partial
		r.Notes = append(r.Notes, "could not correlate Data with a listed container")
	}
	return r
}

// No shell, PATH lookup, package managers, or user-installed tools.
func diskutilJSON(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	plist, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("diskutil: %w", err)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", "--", "-")
	cmd.Stdin = bytes.NewReader(plist)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("plutil: %w", err)
	}
	return out, nil
}

func ReadAPFS(ctx context.Context) APFSReport {
	if runtime.GOOS != "darwin" {
		return APFSReport{State: Unknown, Notes: []string{"APFS collector requires macOS"}}
	}
	list, err := diskutilJSON(ctx, "apfs", "list", "-plist")
	if err != nil {
		return APFSReport{State: Unknown, Notes: []string{err.Error()}}
	}
	info, err := diskutilJSON(ctx, "info", "-plist", "/System/Volumes/Data")
	r := parseAPFS(list, info)
	if err != nil {
		r.Notes = append(r.Notes, err.Error())
	}
	return r
}
