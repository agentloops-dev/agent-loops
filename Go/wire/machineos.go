package wire

import "strings"

// The values of MachineOS and MachineArch (#8195), as Go's GOOS and GOARCH name them.
const (
	OSDarwin    = "darwin"
	OSLinux     = "linux"
	OSWindows   = "windows"
	ArchARM64   = "arm64"
	ArchAMD64   = "amd64"
	UnknownFact = "unknown"
)

// NormalOS is a machine's os in the one form the wire keeps: darwin, linux or windows. macOS
// and macos are darwin (#8195: Alex chose darwin, and macos stays an alias). Anything else is
// "", not known.
func NormalOS(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "darwin", "macos", "osx", "mac":
		return OSDarwin
	case "linux":
		return OSLinux
	case "windows", "win":
		return OSWindows
	}
	return ""
}

// NormalArch is a machine's arch in the one form the wire keeps: arm64 or amd64. aarch64 is
// arm64; x86_64, x86-64 and x64 are amd64. Anything else is "", not known.
func NormalArch(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "arm64", "aarch64":
		return ArchARM64
	case "amd64", "x86_64", "x86-64", "x64":
		return ArchAMD64
	}
	return ""
}

// PlatformOSArch reads os and arch from a host's display platform ("macOS arm64", "Linux
// x86-64"): its first word and its last. An older host says only this (#8195).
func PlatformOSArch(platform string) (os, arch string) {
	fields := strings.Fields(platform)
	if len(fields) == 0 {
		return "", ""
	}
	os = NormalOS(fields[0])
	if len(fields) > 1 {
		arch = NormalArch(fields[len(fields)-1])
	}
	return os, arch
}

// MachineOSArch is a machine's os and arch: what its host said, else what its platform says.
func MachineOSArch(said *MachineOS, saidArch *MachineArch, platform string) (MachineOS, MachineArch) {
	os, arch := PlatformOSArch(platform)
	if said != nil && NormalOS(string(*said)) != "" {
		os = NormalOS(string(*said))
	}
	if saidArch != nil && NormalArch(string(*saidArch)) != "" {
		arch = NormalArch(string(*saidArch))
	}
	return MachineOS(os), MachineArch(arch)
}
