package remote

import (
	"os/exec"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A cloudflared that outlives its GodCLI goes on answering for the address, towards a port that
// is closed: Cloudflare shares the requests between it and the new one, and the phone gets an
// error every other time. So it is held in a job that Windows ends with GodCLI, however GodCLI
// ends, and the ones left by an earlier GodCLI are ended at the start.

func newJob() (windows.Handle, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

func assign(h windows.Handle, cmd *exec.Cmd) error {
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(p)
	return windows.AssignProcessToJobObject(h, p)
}

// ownJob stays open for as long as GodCLI runs.
var ownJob = sync.OnceValues(newJob)

// endWithUs has Windows end a started program when GodCLI ends.
func endWithUs(cmd *exec.Cmd) {
	if h, err := ownJob(); err == nil {
		_ = assign(h, cmd)
	}
}

// endOrphans ends the cloudflared programs running on GodCLI's own configuration that self did
// not start. The user's own tunnels run on another configuration and are left alone.
func endOrphans(config string, self int) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"Get-CimInstance Win32_Process -Filter \"Name='cloudflared.exe'\" | "+
			"Where-Object { $_.CommandLine -and $_.CommandLine.Contains($env:GODCLI_TUNNEL_CONFIG) -and $_.ParentProcessId -ne $env:GODCLI_SELF } | "+
			"ForEach-Object { Stop-Process -Id $_.ProcessId -Force }")
	hideWindow(cmd)
	cmd.Env = env("GODCLI_TUNNEL_CONFIG="+config, "GODCLI_SELF="+strconv.Itoa(self))
	if cmd.Start() != nil {
		return
	}
	t := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	_ = cmd.Wait()
	t.Stop()
}
