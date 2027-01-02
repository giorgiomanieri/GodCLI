package desktop

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const supported = true

// Tests move the install folder, the Start menu folder and the registry keys
// elsewhere: GODCLI_INSTALL_DIR, GODCLI_START_MENU_DIR and GODCLI_REG_ROOT
// (a key under HKEY_CURRENT_USER\Software that stands for
// Software\Microsoft\Windows\CurrentVersion).

// InstallDir is %LOCALAPPDATA%\Programs\GodCLI.
func InstallDir() string {
	if d := os.Getenv("GODCLI_INSTALL_DIR"); d != "" {
		return filepath.Clean(d)
	}
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		return filepath.Join(d, "Programs", "GodCLI")
	}
	return ""
}

func startMenuDir() string {
	if d := os.Getenv("GODCLI_START_MENU_DIR"); d != "" {
		return filepath.Clean(d)
	}
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
}

func regRoot() string {
	if r := os.Getenv("GODCLI_REG_ROOT"); r != "" && strings.HasPrefix(strings.ToLower(r), `software\`) {
		return r
	}
	return `Software\Microsoft\Windows\CurrentVersion`
}

func runKey() string       { return regRoot() + `\Run` }
func uninstallKey() string { return regRoot() + `\Uninstall\GodCLI` }

const runValue = "GodCLI"

func shortcutPath() string { return filepath.Join(startMenuDir(), "GodCLI.lnk") }

// desktopShortcut is the one on the desktop, wherever Windows keeps that folder (OneDrive);
// GODCLI_DESKTOP_DIR moves it. "" when unknown, and in a trial install that did not say where.
func desktopShortcut() string {
	dir := os.Getenv("GODCLI_DESKTOP_DIR")
	if dir == "" && os.Getenv("GODCLI_INSTALL_DIR") == "" {
		dir, _ = windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "GodCLI.lnk")
}

// InstalledVersion is the version of the installed copy, "" when there is none.
func InstalledVersion() string {
	dir := InstallDir()
	if dir == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, ExeName)); err != nil {
		return ""
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey(), registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("DisplayVersion")
	return v
}

// StartWithWindows reports what the registry says now.
func (s *Service) StartWithWindows() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey(), registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runValue)
	return err == nil
}

// SetStartWithWindows adds or removes the Run value that starts GodCLI in the tray.
func (s *Service) SetStartWithWindows(on bool) error {
	if !s.available {
		return ErrUnavailable
	}
	if !on {
		return deleteRunValue()
	}
	return setRunValue(s.exe)
}

func setRunValue(exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey(), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(runValue, `"`+exe+`" --hidden`)
}

func deleteRunValue() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey(), registry.SET_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if err := k.DeleteValue(runValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// Install copies the running program to the install folder, adds the shortcuts
// (Start menu and desktop) and the entry in Windows' installed apps, for the current
// user. It returns the installed executable; the caller starts it.
func (s *Service) Install() (string, error) {
	if !s.available {
		return "", ErrUnavailable
	}
	if s.Installed() {
		return "", ErrAlreadyInstalled
	}
	dir := InstallDir()
	if dir == "" {
		return "", errors.New("no install folder")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(dir, ExeName)
	if err := copyFile(s.exe, target); err != nil {
		return "", fmt.Errorf("copy: %w", err)
	}
	if err := os.MkdirAll(startMenuDir(), 0o755); err == nil {
		if err := createShortcut(shortcutPath(), target, dir); err != nil {
			slog.Warn("Start menu shortcut not created", "error", err)
		}
	}
	if lnk := desktopShortcut(); lnk != "" {
		if err := createShortcut(lnk, target, dir); err != nil {
			slog.Warn("desktop shortcut not created", "error", err)
		}
	}
	if err := writeUninstallEntry(target, dir, s.version); err != nil {
		return "", fmt.Errorf("installed apps entry: %w", err)
	}
	if s.StartWithWindows() {
		_ = setRunValue(target)
	}
	return target, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, to); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func writeUninstallEntry(exe, dir, version string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey(), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, v := range map[string]string{
		"DisplayName":     "GodCLI",
		"DisplayIcon":     `"` + exe + `",0`,
		"DisplayVersion":  version,
		"Publisher":       "GodCLI",
		"UninstallString": `"` + exe + `" --uninstall`,
		"InstallLocation": dir,
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	for name, v := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": sizeKB(exe)} {
		if err := k.SetDWordValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

func sizeKB(path string) uint32 {
	if fi, err := os.Stat(path); err == nil {
		return uint32((fi.Size() + 1023) / 1024)
	}
	return 0
}

// RefreshEntry brings the installed apps entry up to date after an update.
func (s *Service) RefreshEntry() {
	if !s.Installed() {
		return
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey(), registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if cur, _, _ := k.GetStringValue("DisplayVersion"); cur != s.version {
		_ = k.SetStringValue("DisplayVersion", s.version)
	}
	_ = k.SetDWordValue("EstimatedSize", sizeKB(s.exe))
}

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	procMessageBoxW = user32.NewProc("MessageBoxW")
)

// Uninstall removes the program, its shortcuts, the Run value and the
// installed apps entry, and asks whether to delete the data in dataDir too
// (default: keep). The running GodCLI must be closed first. The executable
// is deleted by a hidden command once this process has exited.
func Uninstall(dataDir string) error {
	dir := InstallDir()
	_ = os.Remove(shortcutPath())
	if lnk := desktopShortcut(); lnk != "" {
		_ = os.Remove(lnk)
	}
	_ = deleteRunValue()
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallKey()); err != nil && !errors.Is(err, registry.ErrNotExist) {
		slog.Warn("installed apps entry not removed", "error", err)
	}
	if dataDir != "" && ask("Disinstalla GodCLI",
		"GodCLI è stato rimosso.\n\nEliminare anche i suoi dati?\n"+dataDir+"\n\n(utente, telefoni collegati, impostazioni e immagini allegate; le sessioni di Claude e Codex restano)") {
		if err := os.RemoveAll(dataDir); err != nil {
			slog.Warn("data not deleted", "error", err)
		}
	}
	if dir == "" {
		return nil
	}
	exe := filepath.Join(dir, ExeName)
	// The executable may be this very process: delete it a moment after it exits.
	line := fmt.Sprintf(`/c ping -n 3 127.0.0.1 >nul & del /f /q "%s" "%s.old" "%s.new" & rmdir "%s"`, exe, exe, exe, dir)
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000, CmdLine: "cmd.exe " + line}
	cmd.Dir = os.TempDir()
	return cmd.Start()
}

// ask shows a Yes/No question with No as the default.
func ask(title, text string) bool {
	const mbYesNo, mbIconQuestion, mbDefButton2, mbSetForeground, idYes = 0x4, 0x20, 0x100, 0x10000, 6
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbYesNo|mbIconQuestion|mbDefButton2|mbSetForeground)
	return r == idYes
}

// reveal opens Explorer on the folder of path, with path selected.
func reveal(path string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")

	clsidShellLink = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// comCall calls method idx of the COM object obj.
func comCall(obj unsafe.Pointer, idx int, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, idx*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func hresult(r uintptr, what string) error {
	if int32(r) < 0 {
		return fmt.Errorf("%s: HRESULT 0x%08x", what, uint32(r))
	}
	return nil
}

// createShortcut writes a .lnk to target with IShellLinkW and IPersistFile.
func createShortcut(lnk, target, workDir string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	var link unsafe.Pointer
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, /* CLSCTX_INPROC_SERVER */
		uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link)))
	if err := hresult(r, "CoCreateInstance"); err != nil {
		return err
	}
	defer comCall(link, 2) // Release
	p, _ := windows.UTF16PtrFromString(target)
	d, _ := windows.UTF16PtrFromString(workDir)
	desc, _ := windows.UTF16PtrFromString("GodCLI")
	// IShellLinkW: 7 SetDescription, 9 SetWorkingDirectory, 17 SetIconLocation, 20 SetPath.
	if err := hresult(comCall(link, 20, uintptr(unsafe.Pointer(p))), "SetPath"); err != nil {
		return err
	}
	comCall(link, 9, uintptr(unsafe.Pointer(d)))
	comCall(link, 7, uintptr(unsafe.Pointer(desc)))
	comCall(link, 17, uintptr(unsafe.Pointer(p)), 0)
	var file unsafe.Pointer
	if err := hresult(comCall(link, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file))), "QueryInterface"); err != nil {
		return err
	}
	defer comCall(file, 2)
	l, _ := windows.UTF16PtrFromString(lnk)
	err := hresult(comCall(file, 6, uintptr(unsafe.Pointer(l)), 1), "Save") // IPersistFile::Save
	runtime.KeepAlive(p)
	runtime.KeepAlive(d)
	runtime.KeepAlive(desc)
	runtime.KeepAlive(l)
	return err
}
