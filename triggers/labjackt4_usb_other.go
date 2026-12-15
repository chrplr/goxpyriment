// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build !linux

package triggers

import (
	"fmt"
	"time"
)

// t4USBTransport exists only on Linux; elsewhere use Modbus TCP.
type t4USBTransport struct{}

func (*t4USBTransport) Send([]byte) ([]byte, error) {
	return nil, fmt.Errorf("USB access to the T4 is Linux only")
}

func (*t4USBTransport) Close() error { return nil }

// LabJackT4USBDevices fails: USB access to the T4 is Linux only.
func LabJackT4USBDevices() ([]string, error) {
	return nil, fmt.Errorf("USB access to the T4 is Linux only; connect it by Ethernet and use NewLabJackT4")
}

func openT4USB(string, time.Duration) (*t4USBTransport, error) {
	return nil, fmt.Errorf("USB access to the T4 is Linux only; connect it by Ethernet and use NewLabJackT4")
}
