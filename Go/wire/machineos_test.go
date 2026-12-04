package wire

import "testing"

// An os and arch in their one form, whatever a host or a person wrote (#8195).
func TestMachineOSArchNormalForms(t *testing.T) {
	t.Parallel()
	for platform, want := range map[string][2]string{
		"macOS arm64": {"darwin", "arm64"}, "macOS x86-64": {"darwin", "amd64"}, "Linux x86-64": {"linux", "amd64"},
		"linux aarch64": {"linux", "arm64"}, "windows x86_64": {"windows", "amd64"}, "darwin": {"darwin", ""},
		"Plan9 mips": {"", ""}, "": {"", ""},
	} {
		if os, arch := PlatformOSArch(platform); os != want[0] || arch != want[1] {
			t.Errorf("%q: %q %q, want %v", platform, os, arch, want)
		}
	}
	said, saidArch := MachineOS("macos"), MachineArch("x64")
	if os, arch := MachineOSArch(&said, &saidArch, "Linux arm64"); os != "darwin" || arch != "amd64" {
		t.Errorf("what the host said wins over its platform: %q %q", os, arch)
	}
	bad := MachineOS("beos")
	if os, _ := MachineOSArch(&bad, nil, "Linux arm64"); os != "linux" {
		t.Errorf("an os that is none falls back to the platform: %q", os)
	}
}
