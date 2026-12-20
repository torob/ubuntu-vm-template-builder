package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	diskfs "github.com/diskfs/go-diskfs"
	"github.com/diskfs/go-diskfs/filesystem/iso9660"
	"go.yaml.in/yaml/v4"
)

func TestMatrixConfigDefaultsAndExpansion(t *testing.T) {
	cfg := matrixConfig{
		UbuntuVersions: []ubuntuVersion{
			{Name: "24.04", ISOURL: "https://releases.ubuntu.com/24.04/ubuntu-24.04-live-server-amd64.iso"},
			{Name: "26.04", ISOURL: "https://releases.ubuntu.com/26.04/ubuntu-26.04-live-server-amd64.iso"},
		},
	}
	if err := cfg.normalizeAndValidate(); err != nil {
		t.Fatalf("normalizeAndValidate returned error: %v", err)
	}
	if cfg.ISODir != defaultISODir {
		t.Fatalf("ISODir = %q, want %q", cfg.ISODir, defaultISODir)
	}
	if cfg.WorkDir != defaultWorkDir {
		t.Fatalf("WorkDir = %q, want %q", cfg.WorkDir, defaultWorkDir)
	}
	if cfg.DiskSize != defaultDiskSize {
		t.Fatalf("DiskSize = %q, want %q", cfg.DiskSize, defaultDiskSize)
	}
	if cfg.Concurrency != 1 {
		t.Fatalf("Concurrency = %d, want 1", cfg.Concurrency)
	}
	if cfg.Keep != defaultKeep {
		t.Fatalf("Keep = %q, want %q", cfg.Keep, defaultKeep)
	}

	cases := cfg.expandCases()
	if len(cases) != 12 {
		t.Fatalf("expanded case count = %d, want 12", len(cases))
	}
	if cases[0].ID() != "ubuntu-24.04-raw-uefi" {
		t.Fatalf("first case ID = %q", cases[0].ID())
	}
	if cases[11].ID() != "ubuntu-26.04-vmdk-bios" {
		t.Fatalf("last case ID = %q", cases[11].ID())
	}
}

func TestMatrixConfigValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		cfg  matrixConfig
		want string
	}{
		{
			name: "missing versions",
			cfg:  matrixConfig{},
			want: "ubuntu_versions",
		},
		{
			name: "missing URL",
			cfg: matrixConfig{
				UbuntuVersions: []ubuntuVersion{{Name: "26.04"}},
			},
			want: "iso_url",
		},
		{
			name: "invalid disk",
			cfg: matrixConfig{
				DiskFormats:    []string{"vdi"},
				UbuntuVersions: []ubuntuVersion{{Name: "26.04", ISOURL: "https://example.com/ubuntu.iso"}},
			},
			want: "unsupported disk format",
		},
		{
			name: "invalid boot",
			cfg: matrixConfig{
				BootModes:      []string{"legacy"},
				UbuntuVersions: []ubuntuVersion{{Name: "26.04", ISOURL: "https://example.com/ubuntu.iso"}},
			},
			want: "unsupported boot mode",
		},
		{
			name: "invalid keep",
			cfg: matrixConfig{
				Keep:           "sometimes",
				UbuntuVersions: []ubuntuVersion{{Name: "26.04", ISOURL: "https://example.com/ubuntu.iso"}},
			},
			want: "unsupported keep policy",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.cfg.normalizeAndValidate()
			if err == nil {
				t.Fatal("normalizeAndValidate returned nil error")
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), test.want)
			}
		})
	}
}

func TestLoadMatrixConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "matrix.yaml")
	data := []byte(`
iso_dir: cache
work_dir: runs
disk_size: 25G
concurrency: 3
boot_modes: [uefi]
disk_formats: [qcow2]
keep: all
ubuntu_versions:
  - name: "26.04"
    iso_url: "https://example.com/ubuntu.iso"
    sha256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
`)
	if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := loadMatrixConfig(configPath)
	if err != nil {
		t.Fatalf("loadMatrixConfig returned error: %v", err)
	}
	if err := cfg.normalizeAndValidate(); err != nil {
		t.Fatalf("normalizeAndValidate returned error: %v", err)
	}
	if cfg.ISODir != "cache" || cfg.WorkDir != "runs" || cfg.DiskSize != "25G" || cfg.Concurrency != 3 {
		t.Fatalf("unexpected config after validation: %+v", cfg)
	}
	if len(cfg.expandCases()) != 1 {
		t.Fatalf("expanded cases = %d, want 1", len(cfg.expandCases()))
	}
}

func TestGenerateUserDataUEFI(t *testing.T) {
	data := generateUserData(bootModeUEFI, "e2e-host", "ssh-ed25519 AAAATEST e2e")
	for _, want := range []string{
		"hostname: e2e-host",
		"username: e2euser",
		"allow-pw: true",
		"flag: boot",
		"path: /boot/efi",
		"grub-install --target=x86_64-efi",
		"--removable",
		"ssh-ed25519 AAAATEST e2e",
	} {
		if !strings.Contains(data, want) {
			t.Fatalf("UEFI user-data missing %q in:\n%s", want, data)
		}
	}
	if strings.Contains(data, "bios_grub") {
		t.Fatalf("UEFI user-data contains BIOS partition:\n%s", data)
	}
}

func TestGenerateUserDataBIOS(t *testing.T) {
	data := generateUserData(bootModeBIOS, "e2e-host", "ssh-ed25519 AAAATEST e2e")
	for _, want := range []string{
		"hostname: e2e-host",
		"flag: bios_grub",
		"grub_device: true",
		"ssh-ed25519 AAAATEST e2e",
	} {
		if !strings.Contains(data, want) {
			t.Fatalf("BIOS user-data missing %q in:\n%s", want, data)
		}
	}
	if strings.Contains(data, "/boot/efi") || strings.Contains(data, "--removable") {
		t.Fatalf("BIOS user-data contains UEFI-only config:\n%s", data)
	}
}

func TestGenerateUserDataIsValidYAML(t *testing.T) {
	for _, mode := range []string{bootModeUEFI, bootModeBIOS} {
		t.Run(mode, func(t *testing.T) {
			var root yaml.Node
			data := generateUserData(mode, "e2e-host", "ssh-ed25519 AAAATEST e2e")
			if err := yaml.Unmarshal([]byte(data), &root); err != nil {
				t.Fatalf("generated user-data is not valid YAML: %v\n%s", err, data)
			}
			if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
				t.Fatalf("generated user-data root is not a mapping:\n%s", data)
			}
		})
	}
}

func TestSafeHostname(t *testing.T) {
	got := safeHostname("Ubuntu 26.04_QCOW2_UEFI")
	if got != "ubuntu-26-04-qcow2-uefi" {
		t.Fatalf("safeHostname = %q", got)
	}

	long := safeHostname(strings.Repeat("a", 80))
	if len(long) > 63 {
		t.Fatalf("safeHostname length = %d, want <= 63", len(long))
	}
}

func TestShellQuote(t *testing.T) {
	got := shellQuote("can't")
	want := `'can'"'"'t'`
	if got != want {
		t.Fatalf("shellQuote = %q, want %q", got, want)
	}
}

func TestBootQEMUArgsUseHostCPU(t *testing.T) {
	seedPath := filepath.Join(t.TempDir(), "boot-seed.iso")
	args, err := bootQEMUArgs(t.TempDir(), "image.raw", diskFormatRaw, bootModeBIOS, seedPath, 2222)
	if err != nil {
		t.Fatalf("bootQEMUArgs returned error: %v", err)
	}
	if !hasArgPair(args, "-cpu", "host") {
		t.Fatalf("boot qemu args %v do not use host CPU model", args)
	}
}

func TestBootQEMUArgsAttachSeedISO(t *testing.T) {
	seedPath := filepath.Join(t.TempDir(), "boot-seed.iso")
	args, err := bootQEMUArgs(t.TempDir(), "image.raw", diskFormatRaw, bootModeBIOS, seedPath, 2222)
	if err != nil {
		t.Fatalf("bootQEMUArgs returned error: %v", err)
	}
	wantDrive := "file=" + seedPath + ",format=raw,readonly=on,if=virtio"
	if !hasArgPair(args, "-drive", wantDrive) {
		t.Fatalf("boot qemu args %v missing seed drive %q", args, wantDrive)
	}

	if _, err := bootQEMUArgs(t.TempDir(), "image.raw", diskFormatRaw, bootModeBIOS, "", 2222); err == nil {
		t.Fatal("bootQEMUArgs with empty seed path returned nil error")
	}
}

func TestGenerateBootUserDataIsValidYAML(t *testing.T) {
	const (
		hostname  = "e2e-22-04-raw-bios"
		publicKey = "ssh-ed25519 AAAATEST ubuntu-vm-template-builder-e2e"
	)

	data := generateBootUserData(hostname, publicKey)
	if !strings.HasPrefix(data, "#cloud-config\n") {
		t.Fatalf("boot user-data missing #cloud-config header:\n%s", data)
	}
	if strings.Contains(data, "NOPASSWD") {
		t.Fatalf("boot user-data must not disable sudo password:\n%s", data)
	}

	var parsed struct {
		Hostname  string `yaml:"hostname"`
		SSHPwAuth bool   `yaml:"ssh_pwauth"`
		Users     []struct {
			Name              string   `yaml:"name"`
			Groups            []string `yaml:"groups"`
			Shell             string   `yaml:"shell"`
			LockPasswd        bool     `yaml:"lock_passwd"`
			Passwd            string   `yaml:"passwd"`
			SSHAuthorizedKeys []string `yaml:"ssh_authorized_keys"`
			Sudo              string   `yaml:"sudo"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal([]byte(data), &parsed); err != nil {
		t.Fatalf("generated boot user-data is not valid YAML: %v\n%s", err, data)
	}
	if parsed.Hostname != hostname {
		t.Fatalf("hostname = %q, want %q", parsed.Hostname, hostname)
	}
	if !parsed.SSHPwAuth {
		t.Fatal("ssh_pwauth = false, want true")
	}
	if len(parsed.Users) != 1 {
		t.Fatalf("users count = %d, want 1", len(parsed.Users))
	}
	user := parsed.Users[0]
	if user.Name != guestUsername {
		t.Fatalf("user.name = %q, want %q", user.Name, guestUsername)
	}
	if !reflect.DeepEqual(user.Groups, []string{"sudo"}) {
		t.Fatalf("user.groups = %v, want [sudo]", user.Groups)
	}
	if user.Shell != "/bin/bash" {
		t.Fatalf("user.shell = %q, want /bin/bash", user.Shell)
	}
	if user.LockPasswd {
		t.Fatal("user.lock_passwd = true, want false")
	}
	if user.Passwd != guestPasswordHash {
		t.Fatalf("user.passwd = %q, want %q", user.Passwd, guestPasswordHash)
	}
	if !reflect.DeepEqual(user.SSHAuthorizedKeys, []string{publicKey}) {
		t.Fatalf("user.ssh_authorized_keys = %v, want [%q]", user.SSHAuthorizedKeys, publicKey)
	}
	if user.Sudo != "" {
		t.Fatalf("user.sudo = %q, want empty", user.Sudo)
	}
}

func TestCreateBootSeedISO(t *testing.T) {
	const (
		hostname  = "e2e-24-04-qcow2-uefi"
		publicKey = "ssh-ed25519 AAAATEST ubuntu-vm-template-builder-e2e"
	)

	caseDir := t.TempDir()
	seedPath, err := createBootSeedISO(caseDir, hostname, publicKey)
	if err != nil {
		t.Fatalf("createBootSeedISO returned error: %v", err)
	}
	if seedPath != filepath.Join(caseDir, "boot-seed.iso") {
		t.Fatalf("seedPath = %q, want %q", seedPath, filepath.Join(caseDir, "boot-seed.iso"))
	}

	d, err := diskfs.Open(seedPath, diskfs.WithOpenMode(diskfs.ReadOnly))
	if err != nil {
		t.Fatalf("open boot seed ISO: %v", err)
	}
	defer d.Close()

	fs, err := d.GetFilesystem(0)
	if err != nil {
		t.Fatalf("get ISO filesystem: %v", err)
	}
	defer fs.Close()

	isoFS, ok := fs.(*iso9660.FileSystem)
	if !ok {
		t.Fatalf("filesystem type = %T, want *iso9660.FileSystem", fs)
	}
	if gotLabel := strings.TrimRight(isoFS.Label(), " \x00"); gotLabel != bootSeedVolumeID {
		t.Fatalf("volume label = %q, want %q", gotLabel, bootSeedVolumeID)
	}

	entries, err := isoFS.ReadDir(".")
	if err != nil {
		t.Fatalf("read ISO root dir: %v", err)
	}
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	for _, wantName := range []string{"user-data", "meta-data"} {
		if !names[wantName] {
			t.Fatalf("ISO root entries %v missing Rock Ridge entry %q", names, wantName)
		}
	}

	gotUserData := readBootISOFile(t, isoFS, "/user-data")
	wantUserData := generateBootUserData(hostname, publicKey)
	if gotUserData != wantUserData {
		t.Fatalf("user-data mismatch:\ngot:\n%s\nwant:\n%s", gotUserData, wantUserData)
	}

	gotMetaData := readBootISOFile(t, isoFS, "/meta-data")
	wantMetaData := generateBootMetaData(hostname)
	if gotMetaData != wantMetaData {
		t.Fatalf("meta-data mismatch:\ngot:\n%s\nwant:\n%s", gotMetaData, wantMetaData)
	}

	var parsedMeta struct {
		InstanceID    string `yaml:"instance-id"`
		LocalHostname string `yaml:"local-hostname"`
	}
	if err := yaml.Unmarshal([]byte(gotMetaData), &parsedMeta); err != nil {
		t.Fatalf("meta-data is not valid YAML: %v\n%s", err, gotMetaData)
	}
	if parsedMeta.InstanceID != "iid-"+hostname+"-boot" {
		t.Fatalf("instance-id = %q, want %q", parsedMeta.InstanceID, "iid-"+hostname+"-boot")
	}
	if parsedMeta.LocalHostname != hostname {
		t.Fatalf("local-hostname = %q, want %q", parsedMeta.LocalHostname, hostname)
	}
}

func readBootISOFile(t *testing.T, isoFS *iso9660.FileSystem, filePath string) string {
	t.Helper()
	file, err := isoFS.OpenFile(filePath, os.O_RDONLY)
	if err != nil {
		t.Fatalf("open %s in ISO: %v", filePath, err)
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatalf("read %s in ISO: %v", filePath, err)
	}
	return string(data)
}

func hasArgPair(args []string, name, value string) bool {
	for idx := 0; idx+1 < len(args); idx++ {
		if args[idx] == name && args[idx+1] == value {
			return true
		}
	}
	return false
}
