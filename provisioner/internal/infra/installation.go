package infra

import "fmt"

// InstallationState is the Central-side contract for application bootstrap.
// It deliberately contains no shell/Artisan command or Docker exec payload.
type InstallationState string

const (
	InfrastructureReady             InstallationState = "infrastructure_ready"
	CredentialsReady                InstallationState = "credentials_ready"
	DatabaseConnected               InstallationState = "database_connected"
	ApplicationConfigured           InstallationState = "application_configured"
	Migrating                       InstallationState = "migrating"
	DatabaseInitialized             InstallationState = "database_initialized"
	AwaitingAdministratorOnboarding InstallationState = "awaiting_administrator_onboarding"
	Installing                      InstallationState = "installing"
	InstallationCompleted           InstallationState = "installation_completed"
	ApplicationHealthy              InstallationState = "application_healthy"
	Ready                           InstallationState = "ready"
	InstallationFailed              InstallationState = "installation_failed"
	RecoveryRequired                InstallationState = "recovery_required"
)

// InstallationAction is a fixed allowlist. Arguments and arbitrary commands
// are intentionally absent from this contract.
type InstallationAction string

const (
	VerifyApplicationPrerequisites InstallationAction = "verify_application_prerequisites"
	VerifyProtectedConfiguration   InstallationAction = "verify_protected_configuration"
	VerifyDatabaseConnectivity     InstallationAction = "verify_database_connectivity"
	RunApprovedMigrations          InstallationAction = "run_approved_migrations"
	RunApprovedSeeders             InstallationAction = "run_approved_seeders"
	InspectInstallation            InstallationAction = "inspect_installation"
	VerifyApplicationHealth        InstallationAction = "verify_application_health"
	RecoverInstallation            InstallationAction = "recover_installation"
)

func ValidInstallationAction(a InstallationAction) bool {
	switch a {
	case VerifyApplicationPrerequisites, VerifyProtectedConfiguration, VerifyDatabaseConnectivity, RunApprovedMigrations, RunApprovedSeeders, InspectInstallation, VerifyApplicationHealth, RecoverInstallation:
		return true
	default:
		return false
	}
}

func ValidInstallationTransition(from, to InstallationState) bool {
	if to == InstallationFailed || to == RecoveryRequired {
		return from != Ready
	}
	switch from {
	case "":
		return to == InfrastructureReady
	case InfrastructureReady:
		return to == CredentialsReady
	case CredentialsReady:
		return to == DatabaseConnected
	case DatabaseConnected:
		return to == ApplicationConfigured
	case ApplicationConfigured:
		return to == Migrating
	case Migrating:
		return to == DatabaseInitialized
	case DatabaseInitialized:
		return to == AwaitingAdministratorOnboarding
	case AwaitingAdministratorOnboarding:
		return to == Installing
	case Installing:
		return to == InstallationCompleted
	case InstallationCompleted:
		return to == ApplicationHealthy
	case ApplicationHealthy:
		return to == Ready
	case RecoveryRequired:
		return to == ApplicationConfigured || to == DatabaseConnected
	default:
		return false
	}
}

func ValidateInstallationAction(a InstallationAction) error {
	if !ValidInstallationAction(a) {
		return fmt.Errorf("installation action is not approved")
	}
	return nil
}
