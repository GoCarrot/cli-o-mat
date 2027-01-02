# Changes

## Unreleased

* Add `bom` subcommand, which prints the bill of materials of the images a service is running. `--bom-role-name` names the role for the images' account
* Top-level `--role-name` (env `OMAT_ROLE_NAME`, default `admin`) picks which `<prefix>/roles/<name>` every command assumes. `FindAndAssumeAdminRole` is now `FindAndAssumeRole(omat, name)`.
* Commands no longer read `/omat/organization_prefix`, which nothing used.
* Fatal error output from every command, including `FindAndAssumeRole`'s SSM lookup error, goes to stderr, not stdout, and prints once
* `launch` now uses the launch template's `$Default` version, not `$Latest`, unless `--version` says otherwise
* Teach `launch` subcommand to accept `--run`, which runs a command on the instance and powers it off. keypair-name is optional with it
* Teach `hosts` subcommand to accept an optional launch template prefix, matched the way `launch` does
* Teach `hosts` subcommand to accept `--state`

## 0.0.4

* Update Go, and various dependencies
* Rename organization from FasterBetter to SixtyAI
* Pin Python version
* Update linter configuration
* Minor touchups, per linter recommendations

## 0.0.3

* Teach `images` subcommand to show size of root volume
* Teach `launch` subcommand to accept `--size` option

## 0.0.2

* Teach `launch` subcommand to figure out template from prefix
* Normalize error handling
* Tidy up messaging

## 0.0.1

* Initial release
