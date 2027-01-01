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
omat manual # Show the maual, including what configuration needs to be set up.

omat # List available commands.

omat launch <account> <template> <ssh key> # Launch a new instance from a template.

omat launch <account> <template> --run '<command>' # Run a command on a new instance, then power off.

# A rake task under the service's config, via the base image's teak-rake@ unit:
omat launch <account> <svc>-rake --run 'systemctl start teak-rake@db:version'
# Tasks with args or `-` in them need escaping:
omat launch <account> <svc>-rake --run 'systemctl start "$(systemd-escape --template=teak-rake@.service -- "<task> ARG=1")"'

omat hosts <account> [template] [--state running] # See hosts, optionally only those from a launch template and/or in a state.

omat bom <service> # JSON of the bill of materials (packages, gems, Ruby/Node) of each image a service is running.
omat bom <service> --out dir # Also save the lockfiles and audit ignores each BOM carries, under dir/<ami>/.
omat bom <service> --role-name <name> [--bom-role-name <name>] # Assume <prefix>/roles/<name> in each account, not admin.

omat --role-name <name> <command> # Assume the account role at <prefix>/roles/<name> instead of admin (or set OMAT_ROLE_NAME).

omat help <subcommand> # See help for a specific sub-command.
```
