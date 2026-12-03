package infra

import "testing"

func TestInstallationActionsAreFixedAllowlist(t *testing.T) {
	if !ValidInstallationAction(RunApprovedMigrations) || ValidInstallationAction("artisan migrate --force") {
		t.Fatal("installation command policy is unsafe")
	}
}

func TestInstallationLifecycleTransitions(t *testing.T) {
	valid := [][2]InstallationState{{"", InfrastructureReady}, {InfrastructureReady, CredentialsReady}, {CredentialsReady, DatabaseConnected}, {DatabaseConnected, ApplicationConfigured}, {ApplicationConfigured, Migrating}, {Migrating, DatabaseInitialized}, {DatabaseInitialized, AwaitingAdministratorOnboarding}, {AwaitingAdministratorOnboarding, Installing}, {Installing, InstallationCompleted}, {InstallationCompleted, ApplicationHealthy}, {ApplicationHealthy, Ready}}
	for _, pair := range valid {
		if !ValidInstallationTransition(pair[0], pair[1]) {
			t.Fatalf("transition rejected: %q -> %q", pair[0], pair[1])
		}
	}
	if ValidInstallationTransition(Ready, Installing) || ValidInstallationTransition(AwaitingAdministratorOnboarding, Ready) {
		t.Fatal("invalid installation transition accepted")
	}
}
