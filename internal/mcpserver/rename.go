package mcpserver

import (
	"fmt"
	"strings"

	"github.com/tjcoder-labs/cli/internal/tools"
)

// RenameCommand is /rename: it saves the name tunnels report for this computer,
// or with no name says what it is now.
func RenameCommand(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Sprintf("This computer is called %q. Use /rename <name> to change it, or /rename default to restore the system name.", ComputerName()), nil
	}
	if strings.EqualFold(name, "default") {
		name = ""
	}
	if err := SetComputerName(name); err != nil {
		return "", err
	}
	return fmt.Sprintf("Computer name saved as %q. A tunnel that is already open shows it after it is restarted.", ComputerName()), nil
}

// headlessCommands serves invoke_cli_command where there is no screen.
type headlessCommands struct{}

var _ tools.CLICommandSink = headlessCommands{}

func (headlessCommands) InvokeCLICommand(command string) (string, error) {
	verb, rest, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(command), "/"), " ")
	if strings.EqualFold(verb, "rename") {
		return RenameCommand(rest)
	}
	return "", fmt.Errorf("this computer runs a headless tunnel with no screen; only /rename works here")
}
