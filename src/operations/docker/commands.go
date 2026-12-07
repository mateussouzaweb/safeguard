package docker

import (
	"fmt"
	"os/exec"

	"github.com/mateussouzaweb/safeguard/src/operations/host"
)

func Exec(project, service string, command []string, input, output string) error {
	args := append([]string{"exec", "-T", service}, command...)
	return runCompose(project, args, input, output)
}

func Service(project, action, service string) error {
	return runCompose(project, []string{action, service}, "", "")
}

func Run(project, service string, options, command []string) error {
	args := append([]string{"run", "--rm", "--no-deps"}, options...)
	args = append(args, service)
	return runCompose(project, append(args, command...), "", "")
}

func runCompose(project string, args []string, input, output string) error {
	cmd := exec.Command("docker", append([]string{"compose"}, args...)...)
	cmd.Dir = project
	if err := host.RunCommand(cmd, input, output); err != nil {
		return fmt.Errorf("Docker Compose %s failed (%w); check the service and Docker logs", args[0], err)
	}
	return nil
}
