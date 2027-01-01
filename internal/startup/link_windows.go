package startup

import (
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	ole32            = syscall.NewLazyDLL("ole32.dll")
	coInitialize     = ole32.NewProc("CoInitializeEx")
	coUninitialize   = ole32.NewProc("CoUninitialize")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	deleteValue      = syscall.NewLazyDLL("advapi32.dll").NewProc("RegDeleteValueW")

	classShellLink = guid(0x00021401)
	idShellLink    = guid(0x000214F9)
	idPersistFile  = guid(0x0000010B)
)

// All three names differ only in their first part.
func guid(first uint32) *syscall.GUID {
	return &syscall.GUID{Data1: first, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
}

// object is a COM object: a pointer to its table of methods.
type object struct{ methods *[21]uintptr }

// The places of the methods in the tables of IShellLinkW and IPersistFile.
const (
	queryInterface      = 0
	release             = 2
	setDescription      = 7
	setWorkingDirectory = 9
	setArguments        = 11
	setShowCmd          = 15
	setPath             = 20
	save                = 6
)

func (o *object) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return fmt.Errorf("error %#x", uint32(r))
	}
	return nil
}

func (o *object) text(method int, s string, more ...uintptr) error {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return err
	}
	err = o.call(method, append([]uintptr{uintptr(unsafe.Pointer(p))}, more...)...)
	runtime.KeepAlive(p)
	return err
}

// write makes a shortcut through Windows itself and not through a script, because
// scripts can't handle folders with letters outside the PC's own language. Its
// window starts minimized, because papercrane is a console program.
func write(path, exe, args, about string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := coInitialize.Call(0, 2); int32(r) >= 0 {
		defer coUninitialize.Call()
	}
	var link, file *object
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(classShellLink)), 0, 1, uintptr(unsafe.Pointer(idShellLink)), uintptr(unsafe.Pointer(&link)))
	if int32(r) < 0 || link == nil {
		return fmt.Errorf("error %#x", uint32(r))
	}
	defer link.call(release)
	for _, set := range []struct {
		method int
		text   string
	}{{setPath, exe}, {setArguments, args}, {setDescription, about}, {setWorkingDirectory, filepath.Dir(exe)}} {
		if err := link.text(set.method, set.text); err != nil {
			return err
		}
	}
	if err := link.call(setShowCmd, 7); err != nil {
		return err
	}
	if err := link.call(queryInterface, uintptr(unsafe.Pointer(idPersistFile)), uintptr(unsafe.Pointer(&file))); err != nil {
		return err
	}
	defer file.call(release)
	return file.text(save, path, 1)
}

// approved is where Task Manager notes which shortcuts the user turned off.
func approved(access uint32, use func(syscall.Handle)) {
	name, _ := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder`)
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, name, 0, access, &key) == nil {
		defer syscall.RegCloseKey(key)
		use(key)
	}
}

// turnedOff reports whether the user turned a shortcut off in Task Manager.
func turnedOff(file string) (off bool) {
	approved(syscall.KEY_READ, func(key syscall.Handle) {
		name, _ := syscall.UTF16PtrFromString(file)
		var b [12]byte
		n := uint32(len(b))
		off = syscall.RegQueryValueEx(key, name, nil, nil, &b[0], &n) == nil && n > 0 && b[0]&1 == 1
	})
	return off
}

// turnOn forgets that.
func turnOn(file string) {
	approved(syscall.KEY_WRITE, func(key syscall.Handle) {
		name, _ := syscall.UTF16PtrFromString(file)
		deleteValue.Call(uintptr(key), uintptr(unsafe.Pointer(name)))
	})
}
