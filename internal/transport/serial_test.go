package transport

import (
	"reflect"
	"testing"
)

func TestSortPortsPutsACMThenUSBThenOthers(t *testing.T) {
	infos := []PortInfo{
		{Path: "/dev/ttyS0"},
		{Path: "/dev/ttyUSB1"},
		{Path: "/dev/ttyACM1"},
		{Path: "/dev/ttyACM0"},
		{Path: "/dev/ttyUSB0"},
	}
	sortPorts(infos)
	paths := make([]string, 0, len(infos))
	for _, info := range infos {
		paths = append(paths, info.Path)
	}
	want := []string{"/dev/ttyACM0", "/dev/ttyACM1", "/dev/ttyUSB0", "/dev/ttyUSB1", "/dev/ttyS0"}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("排序结果 = %v\n期望 = %v", paths, want)
	}
}
