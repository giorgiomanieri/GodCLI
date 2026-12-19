//go:build windows

package browser

import (
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// job holds the browser and every process it starts: closing it (also when
// GodCLI itself dies) ends them all, so no browser outlives GodCLI.
type job struct{ h windows.Handle }

var procNtResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

const createSuspended = 0x00000004

// prepare makes the program start suspended (it joins the job before it can
// start any process of its own) and, unless the window is wanted, hidden.
func prepare(cmd *exec.Cmd, visible bool) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createSuspended}
	if !visible {
		cmd.SysProcAttr.HideWindow = true
		cmd.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
	}
}

// startInJob puts the started, suspended program in a new job and lets it run.
func startInJob(cmd *exec.Cmd) (*job, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	j := &job{h: h}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		j.close()
		return nil, err
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME, false, uint32(cmd.Process.Pid))
	if err != nil {
		j.close()
		return nil, err
	}
	defer windows.CloseHandle(p)
	if err := windows.AssignProcessToJobObject(h, p); err != nil {
		j.close()
		return nil, err
	}
	if r, _, _ := procNtResumeProcess.Call(uintptr(p)); r != 0 {
		j.close()
		return nil, syscall.Errno(r)
	}
	return j, nil
}

// close ends every process still in the job.
func (j *job) close() {
	if j != nil && j.h != 0 {
		windows.CloseHandle(j.h)
		j.h = 0
	}
}
