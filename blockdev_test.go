package main

import "testing"

func TestListDisksTransport(t *testing.T) {
	disks, err := listDisks()
	if err != nil {
		t.Fatal(err)
	}
	if len(disks) == 0 {
		t.Skip("no disks on this machine")
	}
	for _, d := range disks {
		t.Logf("%s tran=%q rm=%v parts=%d", d.Path, d.Transport, d.Removable, len(d.Parts))
		for _, p := range d.Parts {
			t.Logf("   %s fs=%q label=%q usb=%v mp=%v", p.Path, p.FSType, p.Label, p.USB, p.Mountpoints)
		}
	}
	usbOnly, err := listPartitions(true)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range usbOnly {
		if !p.USB {
			t.Errorf("usbOnly list contains non-USB partition %s", p.Path)
		}
	}
	t.Logf("usbOnly=%d", len(usbOnly))
}
