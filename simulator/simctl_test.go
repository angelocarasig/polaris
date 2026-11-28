package simulator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// fakeTools writes fake xcrun and df scripts. xcrun appends each call's
// arguments to the returned log, lists the devices in devices.json, and
// answers a clone with CLONE-UDID unless cloneFails. df reports availableKB
// free on any path.
func fakeTools(t *testing.T, availableKB string, devicesJSON string, cloneFails bool) (Simctl, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake tools are shell scripts")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "xcrun.log")
	devices := filepath.Join(dir, "devices.json")
	if err := os.WriteFile(devices, []byte(devicesJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	clone := "echo CLONE-UDID"
	if cloneFails {
		clone = "echo 'Invalid device: Golden' >&2; exit 148"
	}
	xcrun := "#!/bin/sh\n" +
		"echo \"$*\" >>'" + log + "'\n" +
		"case \"$1 $2\" in\n" +
		"'simctl list') cat '" + devices + "' ;;\n" +
		"'simctl clone') " + clone + " ;;\n" +
		"'simctl delete') case \"$3\" in GONE*|00000000-*) echo \"Invalid device: $3\" >&2; exit 148 ;; esac ;;\n" +
		"esac\n"
	df := "#!/bin/sh\n" +
		"echo 'Filesystem 1024-blocks Used Available Capacity Mounted on'\n" +
		"echo \"/dev/disk3s1 976490576 1000 " + availableKB + " 93% $2\"\n"
	for name, script := range map[string]string{"xcrun": xcrun, "df": df} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return Simctl{Xcrun: filepath.Join(dir, "xcrun"), Df: filepath.Join(dir, "df"), DiskPath: dir}, log
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

const twoDevices = `{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-27-2":[
	{"name":"Golden","udid":"GOLDEN-UDID","state":"Shutdown"},
	{"name":"polaris-abcd1234-ALE-12-pilot-1","udid":"OLD-UDID","state":"Booted"},
	{"name":"polaris-ffff0000-ALE-12-pilot-1","udid":"OTHER-PROJECT-UDID","state":"Booted"}]}}`

// TestCloneChecksDiskAndReplacesALeftover checks free space, clears
// unavailable simulators, deletes a leftover clone of the same name, then
// clones the golden simulator. Another project's clone of the same order
// and holder is left alone.
func TestCloneChecksDiskAndReplacesALeftover(t *testing.T) {
	s, log := fakeTools(t, "41943040", twoDevices, false) // 40 GB
	udid, err := s.Clone(context.Background(), "Golden", "polaris-abcd1234-ALE-12-pilot-1")
	if err != nil {
		t.Fatalf("Clone: %v", err)
	}
	if udid != "CLONE-UDID" {
		t.Fatalf("udid = %q", udid)
	}
	want := []string{
		"simctl delete unavailable",
		"simctl list devices --json",
		"simctl shutdown OLD-UDID",
		"simctl delete OLD-UDID",
		"simctl clone Golden polaris-abcd1234-ALE-12-pilot-1",
	}
	if got := calls(t, log); !reflect.DeepEqual(got, want) {
		t.Fatalf("xcrun calls = %q\nwant %q", got, want)
	}
}

// TestCloneRefusesUnderTwentyGBFree refuses before touching any simulator.
func TestCloneRefusesUnderTwentyGBFree(t *testing.T) {
	s, log := fakeTools(t, "12582912", twoDevices, false) // 12 GB
	_, err := s.Clone(context.Background(), "Golden", "polaris-abcd1234-ALE-12-pilot-1")
	if err == nil {
		t.Fatal("Clone with 12 GB free succeeded")
	}
	for _, want := range []string{"12.0 GB free", "needs 20 GB"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to contain %q", err, want)
		}
	}
	if got := calls(t, log); len(got) != 0 {
		t.Fatalf("xcrun called after the disk check failed: %q", got)
	}
}

func TestCloneReportsXcrunsError(t *testing.T) {
	s, _ := fakeTools(t, "41943040", `{"devices":{}}`, true)
	_, err := s.Clone(context.Background(), "Golden", "polaris-abcd1234-ALE-12-pilot-1")
	if err == nil || !strings.Contains(err.Error(), "Invalid device: Golden") {
		t.Fatalf("err = %v, want xcrun's message", err)
	}
}

// TestCloneRefusesANameWithoutThePrefix never clones over, or later
// deletes, a simulator Polaris does not own.
func TestCloneRefusesANameWithoutThePrefix(t *testing.T) {
	s, log := fakeTools(t, "41943040", twoDevices, false)
	if _, err := s.Clone(context.Background(), "Golden", "Golden"); err == nil {
		t.Fatal("Clone named Golden succeeded")
	}
	if got := calls(t, log); len(got) != 0 {
		t.Fatalf("xcrun called: %q", got)
	}
}

func TestListAndDelete(t *testing.T) {
	s, log := fakeTools(t, "41943040", twoDevices, false)
	devices, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if want := []Device{
		{Name: "Golden", UDID: "GOLDEN-UDID"},
		{Name: "polaris-abcd1234-ALE-12-pilot-1", UDID: "OLD-UDID"},
		{Name: "polaris-ffff0000-ALE-12-pilot-1", UDID: "OTHER-PROJECT-UDID"},
	}; !reflect.DeepEqual(devices, want) {
		t.Fatalf("devices = %+v", devices)
	}
	if err := s.Delete(context.Background(), "OLD-UDID"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	want := []string{"simctl list devices --json", "simctl shutdown OLD-UDID", "simctl delete OLD-UDID"}
	if got := calls(t, log); !reflect.DeepEqual(got, want) {
		t.Fatalf("xcrun calls = %q", got)
	}

	// A device that no longer exists is reported as such, not as a failure
	// to retry.
	if err := s.Delete(context.Background(), "GONE-UDID"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("Delete of a gone device = %v, want ErrNoDevice", err)
	}
}

// TestDeleteRemovesTheLeftoverDataFolder removes the clone's folder in the
// device set when simctl leaves it, also once simctl no longer knows the
// device, and leaves every other folder alone.
func TestDeleteRemovesTheLeftoverDataFolder(t *testing.T) {
	s, _ := fakeTools(t, "41943040", twoDevices, false)
	s.DevicesDir = t.TempDir()
	const (
		deleted = "6E2A660D-BA74-486D-9A24-37118FBA8B7D"
		unknown = "00000000-BA74-486D-9A24-37118FBA8B7D"
		other   = "7375390B-F216-490B-BF23-F4991AAA7BBC"
	)
	for _, udid := range []string{deleted, unknown, other, "NOT-A-UDID"} {
		if err := os.MkdirAll(filepath.Join(s.DevicesDir, udid, "data"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, udid := range []string{deleted, unknown} {
		if err := s.Delete(context.Background(), udid); err != nil {
			t.Fatalf("Delete %s: %v", udid, err)
		}
		if _, err := os.Stat(filepath.Join(s.DevicesDir, udid)); !os.IsNotExist(err) {
			t.Fatalf("folder of %s left behind: %v", udid, err)
		}
	}
	// Nothing left at all: the device is gone.
	if err := s.Delete(context.Background(), unknown); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("second Delete of %s = %v, want ErrNoDevice", unknown, err)
	}
	// A name that is not a UDID never names a folder to remove.
	if err := s.Delete(context.Background(), "NOT-A-UDID"); err != nil {
		t.Fatalf("Delete NOT-A-UDID: %v", err)
	}
	for _, udid := range []string{other, "NOT-A-UDID"} {
		if _, err := os.Stat(filepath.Join(s.DevicesDir, udid)); err != nil {
			t.Fatalf("folder of %s removed: %v", udid, err)
		}
	}
}

// TestFreeBytesReadsAroundSpaces finds the Available column when the
// filesystem name or the mount point has spaces in it.
func TestFreeBytesReadsAroundSpaces(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake df is a shell script")
	}
	dir := t.TempDir()
	df := filepath.Join(dir, "df")
	script := "#!/bin/sh\n" +
		"echo 'Filesystem 1024-blocks Used Available Capacity Mounted on'\n" +
		"echo 'map auto home 976490576 1000 4096 1% /Volumes/My Disk'\n"
	if err := os.WriteFile(df, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	free, err := FreeBytes(context.Background(), df, dir)
	if err != nil || free != 4096*1024 {
		t.Fatalf("FreeBytes = %d, %v; want %d", free, err, 4096*1024)
	}
}

// TestFreeBytesParsesDf reads the Available column of POSIX df output.
func TestFreeBytesParsesDf(t *testing.T) {
	s, _ := fakeTools(t, "2048", `{}`, false)
	free, err := FreeBytes(context.Background(), s.Df, s.DiskPath)
	if err != nil || free != 2048*1024 {
		t.Fatalf("FreeBytes = %d, %v; want %d", free, err, 2048*1024)
	}
	if _, err := FreeBytes(context.Background(), filepath.Join(t.TempDir(), "no-df"), "/"); err == nil {
		t.Fatal("FreeBytes with a missing df succeeded")
	}
}
