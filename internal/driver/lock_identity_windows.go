package driver

import (
	"os"
	"runtime"
	"syscall"
)

func lockLinks(f *os.File, _ os.FileInfo) (uint64, error) {
	var info syscall.ByHandleFileInformation
	err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	return uint64(info.NumberOfLinks), err
}
