// Package simulator clones and deletes iOS simulators through xcrun simctl,
// for the leases the loop grants. It only ever clones the golden simulator;
// it never boots, changes or deletes it.
package simulator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/internal/state"
)

// MinFreeBytes is the free disk space a clone needs: a booted clone with an
// app installed grows to several GB, and a full disk corrupts simulators.
const MinFreeBytes = 20 << 30

// ErrNoDevice is a delete refused because the simulator does not exist.
var ErrNoDevice = errors.New("no such simulator")

// Simctl runs xcrun simctl.
type Simctl struct {
	// Xcrun and Df are the commands; empty means "xcrun" and "df".
	Xcrun string
	Df    string
	// DiskPath is a path on the volume clones are written to.
	DiskPath string
}

// Device is a simulator.
type Device struct {
	Name string `json:"name"`
	UDID string `json:"udid"`
}

// Clone clones golden as name and returns the clone's UDID. Before it
// clones it checks there is MinFreeBytes free, deletes unavailable
// simulators, and deletes a clone named name left by a crash.
func (s Simctl) Clone(ctx context.Context, golden, name string) (string, error) {
	if !strings.HasPrefix(name, state.SimClonePrefix) {
		return "", fmt.Errorf("clone name %q does not start with %s", name, state.SimClonePrefix)
	}
	free, err := FreeBytes(ctx, s.df(), s.DiskPath)
	if err != nil {
		return "", err
	}
	if free < MinFreeBytes {
		return "", fmt.Errorf("only %.1f GB free on %s; cloning a simulator needs %d GB. Free disk space (old DerivedData, unused simulators), then acquire again",
			float64(free)/(1<<30), s.DiskPath, MinFreeBytes>>30)
	}
	if _, err := s.simctl(ctx, "delete", "unavailable"); err != nil {
		return "", err
	}
	devices, err := s.List(ctx)
	if err != nil {
		return "", err
	}
	for _, device := range devices {
		if device.Name == name {
			if err := s.Delete(ctx, device.UDID); err != nil {
				return "", fmt.Errorf("delete leftover %s: %w", name, err)
			}
		}
	}
	out, err := s.simctl(ctx, "clone", golden, name)
	if err != nil {
		return "", fmt.Errorf("clone %q as %s: %w", golden, name, err)
	}
	udid := strings.TrimSpace(out)
	if udid == "" {
		return "", fmt.Errorf("clone %q as %s printed no udid", golden, name)
	}
	return udid, nil
}

// Delete shuts a simulator down and deletes it. A simulator that does not
// exist fails with ErrNoDevice.
func (s Simctl) Delete(ctx context.Context, udid string) error {
	// A simulator that is not booted refuses to shut down; delete it anyway.
	_, _ = s.simctl(ctx, "shutdown", udid)
	_, err := s.simctl(ctx, "delete", udid)
	if err != nil && strings.Contains(err.Error(), "Invalid device") {
		return fmt.Errorf("%w: %w", ErrNoDevice, err)
	}
	return err
}

// List returns every simulator, ordered by name.
func (s Simctl) List(ctx context.Context) ([]Device, error) {
	out, err := s.simctl(ctx, "list", "devices", "--json")
	if err != nil {
		return nil, err
	}
	var listing struct {
		Devices map[string][]Device `json:"devices"`
	}
	if err := json.Unmarshal([]byte(out), &listing); err != nil {
		return nil, fmt.Errorf("simctl list devices printed invalid JSON: %w", err)
	}
	var devices []Device
	for _, runtime := range listing.Devices {
		devices = append(devices, runtime...)
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Name < devices[j].Name })
	return devices, nil
}

func (s Simctl) simctl(ctx context.Context, args ...string) (string, error) {
	xcrun := s.Xcrun
	if xcrun == "" {
		xcrun = "xcrun"
	}
	cmd := exec.CommandContext(ctx, xcrun, append([]string{"simctl"}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("simctl %s: %w: %s", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("simctl %s: %w", strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}

func (s Simctl) df() string {
	if s.Df == "" {
		return "df"
	}
	return s.Df
}

// FreeBytes is the space available on path's volume, from POSIX df. The
// filesystem name and the mount point may hold spaces, so the line is read
// from its Capacity column, "<n>%", which follows three numbers: blocks,
// used and available.
func FreeBytes(ctx context.Context, df, path string) (int64, error) {
	out, err := exec.CommandContext(ctx, df, "-Pk", path).Output()
	if err != nil {
		return 0, fmt.Errorf("check free disk space on %s: %w", path, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return 0, errors.New("df printed no volume line: " + strings.TrimSpace(string(out)))
	}
	fields := strings.Fields(lines[len(lines)-1])
	for i := 4; i < len(fields); i++ {
		if !capacityField.MatchString(fields[i]) {
			continue
		}
		numbers := fields[i-3 : i]
		values := make([]int64, 0, 3)
		for _, n := range numbers {
			v, err := strconv.ParseInt(n, 10, 64)
			if err != nil {
				break
			}
			values = append(values, v)
		}
		if len(values) == 3 {
			return values[2] * 1024, nil
		}
	}
	return 0, errors.New("df volume line has no capacity column: " + lines[len(lines)-1])
}

// capacityField is df's Capacity column, such as "93%".
var capacityField = regexp.MustCompile(`^[0-9]+%$`)
