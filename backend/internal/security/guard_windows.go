//go:build windows && release

package security

import (
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	procIsDebuggerPresent          = kernel32.NewProc("IsDebuggerPresent")
	procCheckRemoteDebuggerPresent = kernel32.NewProc("CheckRemoteDebuggerPresent")
	procGetCurrentProcess          = kernel32.NewProc("GetCurrentProcess")
	procSetErrorMode               = kernel32.NewProc("SetErrorMode")
	procCreateToolhelp32Snapshot   = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW            = kernel32.NewProc("Process32FirstW")
	procProcess32NextW             = kernel32.NewProc("Process32NextW")
)

type processEntry32W struct {
	Size              uint32
	Usage             uint32
	ProcessID         uint32
	DefaultHeapID     uintptr
	ModuleID          uint32
	Threads           uint32
	ParentProcessID   uint32
	PriClassBase      int32
	Flags             uint32
	ExeFile           [260]uint16
}

var blockedDebuggerTools = []string{
	"x64dbg.exe",
	"x32dbg.exe",
	"ollydbg.exe",
	"ida.exe",
	"ida64.exe",
	"idaq.exe",
	"idaq64.exe",
	"ghidra",
	"cheatengine",
	"processhacker",
	"httpdebugger",
	"fiddler.exe",
	"dnspy.exe",
	"wireshark.exe",
}

func checkActiveDebugger() {
	if r1, _, _ := procIsDebuggerPresent.Call(); r1 != 0 {
		os.Exit(1)
	}
	hProc, _, _ := procGetCurrentProcess.Call()
	var remote int32
	if r1, _, _ := procCheckRemoteDebuggerPresent.Call(hProc, uintptr(unsafe.Pointer(&remote))); r1 != 0 && remote != 0 {
		os.Exit(1)
	}
}

func checkAnalyzerProcesses() {
	const th32csSnapProcess = 0x00000002
	snap, _, _ := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if snap == uintptr(syscall.InvalidHandle) || snap == 0 {
		return
	}
	defer syscall.CloseHandle(syscall.Handle(snap))

	var entry processEntry32W
	entry.Size = uint32(unsafe.Sizeof(entry))
	r1, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	for r1 != 0 {
		name := strings.ToLower(syscall.UTF16ToString(entry.ExeFile[:]))
		for _, blocked := range blockedDebuggerTools {
			if strings.Contains(name, blocked) {
				os.Exit(1)
			}
		}
		r1, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	}
}

// HardenProcess disables Windows crash/error dialogs, checks for attached debuggers or analysis tools,
// and keeps a periodic watchdog running in release builds.
func HardenProcess() {
	const semNoGPFaultErrorBox = 0x0002
	const semFailCriticalErrors = 0x0001
	_, _, _ = procSetErrorMode.Call(semFailCriticalErrors | semNoGPFaultErrorBox)

	checkActiveDebugger()
	checkAnalyzerProcesses()

	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			checkActiveDebugger()
			checkAnalyzerProcesses()
		}
	}()
}
