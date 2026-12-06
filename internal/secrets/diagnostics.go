package secrets

type DiagnosticDetail struct {
	Stage             string `json:"stage"`
	Classification    string `json:"classification"`
	RecommendedAction string `json:"recommendedAction"`
	Retryable         bool   `json:"retryable"`
}

func Explain(code string) *DiagnosticDetail {
	var d DiagnosticDetail
	switch code {
	case "SecretProviderUnavailable", "SecretProviderTimeout":
		d = DiagnosticDetail{"SecretResolution", "Provider", "Check the provider availability and outbound HTTPS policy.", true}
	case "ProviderCredentialsUnavailable":
		d = DiagnosticDetail{"Authentication", "Provider", "Check the custody key and replace credentials for the approved scope if necessary.", false}
	case "ProviderAuthenticationNotVerified":
		d = DiagnosticDetail{"Authentication", "Information", "Token authentication and scope are not verified here. Test an approved individual reference to verify access.", false}
	case "SecretProviderTlsInvalid":
		d = DiagnosticDetail{"SecretResolution", "Transport", "Review the provider hostname, certificate chain and executor trust roots.", false}
	case "SecretProviderDisabled", "SecretProviderConfigurationInvalid", "AuthenticationProfileUnavailable", "SecretProviderAuthenticationFailed":
		d = DiagnosticDetail{"SecretResolution", "Provider", "Review the deployment profile, machine identity and provider configuration.", false}
	case "SecretReferenceDisabled", "SecretNotFound", "SecretResolutionFailed":
		d = DiagnosticDetail{"SecretResolution", "Reference", "Verify the approved external location and read permission.", false}
	case "SecretAccessDenied":
		d = DiagnosticDetail{"Authorization", "Access", "Review the executor identity, approved references and monitoring account permissions.", false}
	case "SecretBindingDenied", "SecretBindingRevisionMismatch":
		d = DiagnosticDetail{"DestinationAuthorization", "Binding", "Review the exact destination and approve the current configuration.", false}
	case "InsecureTransportDenied":
		d = DiagnosticDetail{"TlsValidation", "Transport", "Configure verified TLS for this destination.", false}
	case "CredentialRejected":
		d = DiagnosticDetail{"ServiceAuthentication", "Credential", "Verify the monitoring account and current external credential.", false}
	case "AuthenticationSucceeded", "CredentialedRequestAccepted", "DatabaseSessionAccepted":
		d = DiagnosticDetail{"ServiceAuthentication", "Information", "", false}
	case "OperationalCheckFailed", "OperationalCheckUnavailable":
		d = DiagnosticDetail{"OperationalValidation", "Operation", "Review the fixed health operation and the monitoring account permissions.", false}
	default:
		return nil
	}
	return &d
}
