package cmd //nolint:testpackage

import "testing"

func TestRoleNameDefaultsToAdminUnlessTheEnvSaysOtherwise(t *testing.T) {
	t.Setenv(roleNameEnv, "")

	if got := envOr(roleNameEnv, "admin"); got != "admin" {
		t.Errorf("default: got %q", got)
	}

	t.Setenv(roleNameEnv, "bom")

	if got := envOr(roleNameEnv, "admin"); got != "bom" {
		t.Errorf("env: got %q", got)
	}

	// The default is read from the environment at init, so this fails if
	// OMAT_ROLE_NAME is set when the tests run.
	flag := rootCmd.PersistentFlags().Lookup("role-name")
	if flag == nil || flag.DefValue != "admin" {
		t.Errorf("--role-name default is not admin: %+v", flag)
	}
}
