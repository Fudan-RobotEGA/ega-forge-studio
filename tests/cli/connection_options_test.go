package utils

import (
	"testing"

	"github.com/spf13/cobra"

	"egaforge/studio/src/core/config"
)

func TestConnectionOptionsPrecedence(t *testing.T) {
	const configured = "host:\n  port: configured\n  baudrate: 921600\n  timeout: 0.4\n"
	cases := []struct {
		name   string
		source string
		env    string
		args   []string
		want   ConnectionOptions
	}{
		{"defaults", "host: {}", "", nil, ConnectionOptions{Baudrate: 115200, Timeout: 0.1}},
		{"configuration", configured, "", nil, ConnectionOptions{Port: "configured", Baudrate: 921600, Timeout: 0.4}},
		{"environment", configured, "environment", nil, ConnectionOptions{Port: "environment", Baudrate: 921600, Timeout: 0.4}},
		{"flags", configured, "environment", []string{"--port", "explicit", "--baudrate", "460800", "--timeout", "2"}, ConnectionOptions{Port: "explicit", Baudrate: 460800, Timeout: 2}},
		{"explicit-zero", configured, "", []string{"--baudrate", "0", "--timeout", "0"}, ConnectionOptions{Port: "configured"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("EGA_PORT", test.env)
			cfg, err := config.Parse(".", "robot.yaml", "robot", []byte(test.source))
			if err != nil {
				t.Fatal(err)
			}
			command := &cobra.Command{Use: "test"}
			flags := AddConnectionFlags(command)
			if err := command.ParseFlags(test.args); err != nil {
				t.Fatal(err)
			}
			if got := flags.Resolve(command, cfg); got != test.want {
				t.Fatalf("连接选项 = %+v，期望 %+v", got, test.want)
			}
		})
	}
}
