// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build linux

package triggers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// LabJack T4 over USB, through the kernel's usbfs (/dev/bus/usb/BBB/DDD), with
// the same ioctls as the FT232H driver: no LJM, no libusb, no cgo.
//
// The T4 has one vendor-specific interface. Modbus TCP frames, MBAP header
// included, go out on bulk endpoint 0x01 and the replies come back on 0x82;
// endpoints 0x03/0x83 carry streaming, which is not used here.
const (
	t4USBVendorID  = 0x0cd5
	t4USBProductID = 0x0004

	t4USBEPOut = 0x01
	t4USBEPIn  = 0x82

	// t4USBMaxReply bounds one reply. The registers read here answer in 13
	// bytes; the buffer only has to be larger than any reply, since usbfs
	// ends a bulk read at the first short packet.
	t4USBMaxReply = 1040
)

// t4USBTransport is a modbus.Transporter that carries Modbus TCP frames over
// the T4's USB bulk endpoints.
type t4USBTransport struct {
	mu      sync.Mutex // one request/reply exchange at a time
	fd      int        // -1 once closed
	path    string
	timeout time.Duration
}

// LabJackT4USBDevices returns the usbfs node of every LabJack T4 on USB, in
// sysfs order. It returns an empty list, not an error, when there is none.
func LabJackT4USBDevices() ([]string, error) {
	const sysUSB = "/sys/bus/usb/devices"
	entries, err := os.ReadDir(sysUSB)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", sysUSB, err)
	}
	var paths []string
	for _, e := range entries {
		dir := filepath.Join(sysUSB, e.Name())
		vid, err1 := ft232hReadHexFile(filepath.Join(dir, "idVendor"))
		pid, err2 := ft232hReadHexFile(filepath.Join(dir, "idProduct"))
		if err1 != nil || err2 != nil || vid != t4USBVendorID || pid != t4USBProductID {
			continue
		}
		bus, err3 := ft232hReadIntFile(filepath.Join(dir, "busnum"))
		dev, err4 := ft232hReadIntFile(filepath.Join(dir, "devnum"))
		if err3 != nil || err4 != nil {
			continue
		}
		paths = append(paths, fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, dev))
	}
	return paths, nil
}

// openT4USB opens a T4's usbfs node and claims its interface.
func openT4USB(path string, timeout time.Duration) (*t4USBTransport, error) {
	// The ioctl structures below are laid out for 64-bit Linux, as in the
	// FT232H driver. On a 32-bit kernel the pointer is 4 bytes, the structure
	// shorter and the ioctl number different: refuse rather than send garbage.
	if unsafe.Sizeof(usbdevfsBulktransfer{}) != 24 {
		return nil, fmt.Errorf("USB access to the T4 needs 64-bit Linux")
	}
	if timeout <= 0 {
		timeout = t4DefaultTimeout
	}
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.EACCES) {
			return nil, fmt.Errorf("open %s: %w (install LabJack's udev rule, or add one "+
				`granting access to idVendor "0cd5", then replug the T4)`, path, err)
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	var ifnum uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), usbdevfsClaimInterface, uintptr(unsafe.Pointer(&ifnum))); errno != 0 {
		syscall.Close(fd)
		if errno == syscall.EBUSY {
			return nil, fmt.Errorf("claim %s: %w (another program, e.g. LJM or Kipling, holds the T4)", path, errno)
		}
		return nil, fmt.Errorf("claim %s: %w", path, errno)
	}
	return &t4USBTransport{fd: fd, path: path, timeout: timeout}, nil
}

// Send writes one Modbus TCP request and returns the reply carrying the same
// transaction ID. It implements modbus.Transporter.
//
// A reply with another ID answers an earlier request whose read timed out:
// it is discarded. Without that, one late reply would shift every read after
// it by one, each returning the previous request's answer.
func (u *t4USBTransport) Send(req []byte) ([]byte, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.fd < 0 {
		return nil, fmt.Errorf("%s: device closed", u.path)
	}
	if len(req) < 2 {
		return nil, fmt.Errorf("request of %d bytes has no transaction ID", len(req))
	}
	deadline := time.Now().Add(u.timeout)
	if _, err := t4USBBulk(u.fd, t4USBEPOut, req, u.timeout); err != nil {
		return nil, fmt.Errorf("USB write: %w", err)
	}
	buf := make([]byte, t4USBMaxReply)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return nil, fmt.Errorf("USB read: no reply to transaction %d within %v",
				uint16(req[0])<<8|uint16(req[1]), u.timeout)
		}
		n, err := t4USBBulk(u.fd, t4USBEPIn, buf, left)
		if err != nil {
			return nil, fmt.Errorf("USB read: %w", err)
		}
		if n >= 2 && buf[0] == req[0] && buf[1] == req[1] {
			return append([]byte(nil), buf[:n]...), nil
		}
	}
}

// Close releases the device. Safe to call more than once.
func (u *t4USBTransport) Close() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.fd < 0 {
		return nil
	}
	err := syscall.Close(u.fd) // releases the claimed interface too
	u.fd = -1
	return err
}

// t4USBBulk runs one bulk transfer on ep and returns the bytes transferred.
func t4USBBulk(fd int, ep uint32, data []byte, timeout time.Duration) (int, error) {
	ms := max(timeout.Milliseconds(), 1) // 0 would mean no timeout at all
	bt := usbdevfsBulktransfer{
		ep:      ep,
		len:     uint32(len(data)),
		timeout: uint32(ms),
		data:    uintptr(unsafe.Pointer(&data[0])),
	}
	n, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), usbdevfsBulk, uintptr(unsafe.Pointer(&bt)))
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}
