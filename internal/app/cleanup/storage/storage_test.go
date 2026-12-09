package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestHardlinksAndSymlinks(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "original")
	if err := os.WriteFile(p, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(p, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("not scanned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	outdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outdir, "hidden"), []byte("not scanned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outdir, filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	// Darwin's /var is a symlink; canonicalize only the fixture root.
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), root, 100)
	if f.State != Complete || f.LogicalBytes != 5 || f.UniqueFiles != 1 || f.HardlinkAliases != 1 || f.MultiplyLinkedFiles != 1 || f.SkippedSymlinks != 2 {
		t.Fatalf("unexpected footprint: %+v", f)
	}
	if estimate(ConditionalSafe, f) != nil {
		t.Fatal("linked candidate should have no reclaim estimate")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal(err)
	}
}

func TestSparseAndProtected(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "Docker.raw")
	fh, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = fh.Truncate(32 << 30); err != nil {
		fh.Close()
		t.Fatal(err)
	}
	if err = fh.Close(); err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), p, 100)
	if f.State != Complete || f.LogicalBytes != 32<<30 || f.AllocatedBytes > f.LogicalBytes {
		t.Fatalf("%+v", f)
	}
	e := estimate(Protected, f)
	if e == nil || e.MaxBytes != 0 {
		t.Fatalf("protected candidate must be excluded: %+v", e)
	}
}

func TestUnknownAndPartial(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if f := Scan(context.Background(), filepath.Join(root, "missing"), 10); f.State != Missing {
		t.Fatalf("%+v", f)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if f := Scan(context.Background(), link, 10); f.State != Unknown {
		t.Fatalf("%+v", f)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), root, 1)
	if f.State != Partial || estimate(ConditionalSafe, f) != nil {
		t.Fatalf("%+v", f)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if f := Scan(ctx, root, 100); f.State != Partial {
		t.Fatalf("%+v", f)
	}
}

func TestPermissionDeniedIsPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode 000 directories")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(root, "blocked")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "secret"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	f := Scan(context.Background(), root, 100)
	if f.State != Partial || f.Errors == 0 || f.UniqueFiles != 0 || f.LogicalBytes != 0 {
		t.Fatalf("inaccessible data must not read as empty: %+v", f)
	}
}

func TestConditionalEstimate(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cache"), make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	f := Scan(context.Background(), root, 100)
	e := estimate(ConditionalSafe, f)
	if f.State != Complete || e == nil || e.MinBytes != 0 || e.MaxBytes != f.AllocatedBytes {
		t.Fatalf("unexpected estimate: %+v %+v", f, e)
	}
}

func TestAPFSAccounting(t *testing.T) {
	list := []byte(`{"Containers":[{"ContainerReference":"disk3","CapacityCeiling":245100000000,"CapacityFree":3000000000,"Volumes":[{"DeviceIdentifier":"disk3s5","Roles":["Data"],"CapacityInUse":188500000000},{"DeviceIdentifier":"disk3s6","Roles":["VM"],"CapacityInUse":15000000000}]}]}`)
	info := []byte(`{"APFSContainerReference":"disk3"}`)
	r := parseAPFS(list, info)
	if r.State != Complete || r.DataContainer != "disk3" || r.PurgeableBytes != nil || *r.Containers[0].CapacityFree != 3000000000 {
		t.Fatalf("%+v", r)
	}
	if r := parseAPFS(list, nil); r.State != Partial {
		t.Fatalf("%+v", r)
	}
	if r := parseAPFS([]byte("{}"), info); r.State != Unknown {
		t.Fatalf("%+v", r)
	}
	badCapacity := []byte(`{"Containers":[{"ContainerReference":"disk3","CapacityCeiling":100,"CapacityFree":200,"Volumes":[]}]}`)
	if r := parseAPFS(badCapacity, info); r.State != Partial || r.Containers[0].CapacityUsed != nil {
		t.Fatalf("%+v", r)
	}
	missingVolumeCapacity := []byte(`{"Containers":[{"ContainerReference":"disk3","CapacityCeiling":100,"CapacityFree":40,"Volumes":[{"DeviceIdentifier":"disk3s5","Roles":["Data"]}]}]}`)
	if r := parseAPFS(missingVolumeCapacity, info); r.State != Partial {
		t.Fatalf("%+v", r)
	}
}

func TestProfileAndRegistry(t *testing.T) {
	for _, name := range []string{"Default", "Profile 3"} {
		if !chromeProfile(name) {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"Guest Profile", "Profile ../Other", "Profile bogus"} {
		if chromeProfile(name) {
			t.Fatal(name)
		}
	}
	seen := map[string]bool{}
	for _, rule := range Registry() {
		if seen[rule.ID] || rule.Version != 1 || !rule.MetadataOnly {
			t.Fatalf("invalid rule: %+v", rule)
		}
		seen[rule.ID] = true
		if rule.Risk == ConditionalSafe && len(rule.Preconditions) == 0 {
			t.Fatalf("missing preconditions: %+v", rule)
		}
	}
}
