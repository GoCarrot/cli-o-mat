# cli-o-mat

A useful CLI tool for interacting with Omat-based infrastructure.

## Workstation Setup

This assumes you have HomeBrew set up and functioning properly.  Additionally, you will need a
functioning git install.  It is recommended that you use the one installable from HomeBrew, or
install your own.  The one provided by Apple is not recommended.

```bash
brew bundle --no-upgrade

eval "$(gimme $(<.go-version))"

make setup
```

## Working on the Code

```bash
eval "$(gimme $(<.go-version))" # Activate the pertinent Go version.

make # See what make targets are available

make compile # Compile things.

make fmt # Format code
make lint # Lint code
make fix # Fix some anti-patterns in code

make build # Run tests, generate code, compile code

make dist # Like `make build`, but build a distributable (fat) binary
```

## Usage

```bash
omat # List available commands.

omat launch <account> <template> <ssh key> # Launch a new instance from a template.

omat launch <account> <template> --run '<command>' # Run a command on a new instance, then terminate it.

omat hosts <account> [template] [--state running] # See hosts, optionally only those from a launch template and/or in a state.

omat help <subcommand> # See help for a specific sub-command.
```

### `launch --run`

`omat` returns once the instance is launched, before the command finishes. The instance runs the command, logs
`command finished: <command> (exit <status>)`, and powers off, which terminates it. It does that whether the command
passed or failed.

The command's output and that line go to the instance's journal. Teak's base image ships the journal to the CloudWatch
log group `/teak/server/<environment>/ancillary/systemd`. If the line is missing, don't assume the command succeeded.

To run a rake task with an app's config, first set up the app's `rake` task: see
[appomat's "Adding a task"](https://github.com/GoCarrot/terraform-aws-appomat#adding-a-task). Teak's full setup is in
the employee handbook (private),
[Running a rake task on its own instance](https://github.com/GoCarrot/employee-handbook/blob/main/src/Engineering/Deployment_Architecture.md#running-a-rake-task-on-its-own-instance).
Then:

```bash
omat launch <account> <app>-rake --run 'systemctl start teak-rake@db:version'

# A rake task with args, or with `-` in its name, needs escaping:
omat launch <account> <app>-rake --run 'systemctl start "$(systemd-escape --template=teak-rake@.service -- "<rake-task> ARG=1")"'
```
