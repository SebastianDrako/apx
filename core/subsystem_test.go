package core

/*	License: GPLv3
	Authors:
		Vanilla OS Contributors <https://github.com/vanilla-os/>
	Copyright: 2024
	Description: Tests for SubSystem home directory persistence across machine restarts.
*/

import (
	"strings"
	"testing"
)

// --- helpers ----------------------------------------------------------------

func fakeStack(name string) *Stack {
	return &Stack{Name: name, Base: "docker.io/library/alpine:latest"}
}

func fakeContainer(name, stackName, home string) *dboxContainer {
	labels := map[string]string{
		"name":  name,
		"stack": stackName,
	}
	if home != "" {
		labels["home"] = home
	}
	return &dboxContainer{
		Name:   "apx-" + strings.ToLower(name),
		Status: "running",
		Labels: labels,
	}
}

// --- buildCreateLabels ------------------------------------------------------

// TestBuildCreateLabels_HomeIsPersisted asserts that a non-empty Home value is
// stored in the container labels so it can be recovered after a machine restart.
//
// This test FAILS on the current code (bug present) and PASSES once the fix is
// applied.
func TestBuildCreateLabels_HomeIsPersisted(t *testing.T) {
	s := &SubSystem{
		Name:  "mybox",
		Home:  "/custom/home/mybox",
		Stack: fakeStack("alpine"),
	}

	labels := buildCreateLabels(s)

	got, ok := labels["home"]
	if !ok {
		t.Fatal(
			"BUG: buildCreateLabels() does not include the 'home' label.\n" +
				"The custom home directory will be lost after a machine restart because\n" +
				"it is passed to distrobox at creation time but never stored as a container label.",
		)
	}
	if got != s.Home {
		t.Errorf("home label = %q; want %q", got, s.Home)
	}
}

// TestBuildCreateLabels_EmptyHome asserts that an empty Home does NOT produce a
// spurious label (no regression for the default case).
func TestBuildCreateLabels_EmptyHome(t *testing.T) {
	s := &SubSystem{
		Name:  "mybox",
		Home:  "",
		Stack: fakeStack("alpine"),
	}

	labels := buildCreateLabels(s)

	if _, ok := labels["home"]; ok {
		t.Error("home label should be absent when SubSystem.Home is empty")
	}
}

// TestBuildCreateLabels_OtherFields checks that mandatory labels are always set.
func TestBuildCreateLabels_OtherFields(t *testing.T) {
	s := &SubSystem{
		Name:                 "box",
		Home:                 "/h",
		Stack:                fakeStack("ubuntu"),
		IsManaged:            true,
		HasInit:              true,
		IsUnshared:           true,
		HasNvidiaIntegration: true,
	}

	labels := buildCreateLabels(s)

	for _, key := range []string{"stack", "name", "managed", "hasInit", "unshared", "nvidia"} {
		if _, ok := labels[key]; !ok {
			t.Errorf("expected label %q to be present", key)
		}
	}
}

// --- subsystemFromContainer -------------------------------------------------

// TestSubsystemFromContainer_HomeIsRestored asserts that when a container has a
// "home" label (written at creation time), LoadSubSystem / ListSubSystems
// correctly restore the Home field so the subsystem behaves identically after a
// machine restart.
//
// This test FAILS on the current code (bug present) and PASSES once the fix is
// applied.
func TestSubsystemFromContainer_HomeIsRestored(t *testing.T) {
	const wantHome = "/custom/home/mybox"

	container := fakeContainer("mybox", "alpine", wantHome)
	s := subsystemFromContainer(container, fakeStack("alpine"), false)

	if s.Home != wantHome {
		t.Fatalf(
			"BUG: subsystemFromContainer() does not restore Home from the 'home' label.\n"+
				"After a machine restart, SubSystem.Home = %q; want %q.\n"+
				"Any operation that depends on the custom home directory will silently use the default.",
			s.Home, wantHome,
		)
	}
}

// TestSubsystemFromContainer_NoHome asserts that Home stays empty when the
// container has no "home" label (default case, no regression).
func TestSubsystemFromContainer_NoHome(t *testing.T) {
	container := fakeContainer("mybox", "alpine", "")
	s := subsystemFromContainer(container, fakeStack("alpine"), false)

	if s.Home != "" {
		t.Errorf("Home = %q; want empty when no home label is present", s.Home)
	}
}

// TestSubsystemFromContainer_FieldMapping checks that all other fields are
// mapped correctly and Home persistence does not break anything.
func TestSubsystemFromContainer_FieldMapping(t *testing.T) {
	container := &dboxContainer{
		Name:   "apx-mybox",
		Status: "running",
		Labels: map[string]string{
			"name":    "mybox",
			"stack":   "alpine",
			"hasInit": "true",
			"managed": "true",
			"unshared": "true",
			"home":    "/h",
		},
	}
	stack := fakeStack("alpine")

	s := subsystemFromContainer(container, stack, true)

	tests := []struct {
		field string
		got   interface{}
		want  interface{}
	}{
		{"Name", s.Name, "mybox"},
		{"InternalName", s.InternalName, "apx-mybox"},
		{"Status", s.Status, "running"},
		{"HasInit", s.HasInit, true},
		{"IsManaged", s.IsManaged, true},
		{"IsRootfull", s.IsRootfull, true},
		{"IsUnshared", s.IsUnshared, true},
	}

	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %v; want %v", tt.field, tt.got, tt.want)
		}
	}
}

// --- round-trip -------------------------------------------------------------

// TestHomeRoundTrip is an end-to-end simulation of the bug:
//  1. A SubSystem is created with a custom Home.
//  2. buildCreateLabels() generates the labels that would be stored on the container.
//  3. The machine restarts; subsystemFromContainer() reconstructs the SubSystem
//     from those stored labels.
//  4. The recovered Home must equal the original Home.
//
// This test FAILS on the current code and PASSES once both halves of the fix
// are applied.
func TestHomeRoundTrip(t *testing.T) {
	const originalHome = "/data/homes/alice"

	original := &SubSystem{
		Name:  "alice",
		Home:  originalHome,
		Stack: fakeStack("fedora"),
	}

	// Step 1 – simulate Create(): build labels that will be stored on the container.
	labels := buildCreateLabels(original)

	// Step 2 – simulate a machine restart: reconstruct from stored labels.
	storedContainer := &dboxContainer{
		Name:   genInternalName(original.Name),
		Status: "exited",
		Labels: labels,
	}
	recovered := subsystemFromContainer(storedContainer, fakeStack("fedora"), false)

	if recovered.Home != originalHome {
		t.Errorf(
			"home directory not preserved across restart:\n"+
				"  created with Home = %q\n"+
				"  recovered with Home = %q\n"+
				"Fix: store s.Home as labels[\"home\"] in buildCreateLabels() and\n"+
				"     read container.Labels[\"home\"] back in subsystemFromContainer().",
			originalHome, recovered.Home,
		)
	}
}
