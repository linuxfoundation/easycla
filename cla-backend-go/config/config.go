// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go/aws/session"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
)

var easyCLAConfig Config

// Config data model
type Config struct {
	// Auth0
	Auth0 Auth0 `json:"auth0"`

	// Auth0Platform config
	Auth0Platform Auth0Platform `json:"auth0_platform"`

	// APIGatewayURL is the API gateway URL - old variable which is set by the old cla-auth0-gateway SSM key
	APIGatewayURL string `json:"api_gateway_url"`
	// PlatformAPIGatewayURL is the platform API gateway URL
	PlatformAPIGatewayURL string `json:"platform_api_gateway_url"`

	// EnableCLAServiceForParent is a configuration flag to indicate if we should set the enable_services=[CLA] attribute on the parent project object in the project service when a child project is associated with a CLA group. This determines the v2 project console experience/behavior."
	EnableCLAServiceForParent bool `json:"enable_cla_service_for_parent"`

	// SignatureQueryDefault is a flag to indicate how a default signature query should return data - show only 'active' signatures or 'all' signatures when no other query signed/approved params are provided
	SignatureQueryDefault string `json:"signature_query_default"`
	// SignatureQueryDefaultValue the default value for the SignatureQueryDefault configuration value
	SignatureQueryDefaultValue string `json:"signature_query_default_value"`

	// SFDC

	// GitHub

	// Docusign

	// Docraptor
	Docraptor Docraptor `json:"docraptor"`

	// LF Identity

	// AWS
	AWS AWS `json:"aws"`

	// GitHub Application
	GitHub GitHub `json:"github"`

	// Gitlab Application
	Gitlab Gitlab `json:"gitlab"`

	// Dynamo Session Store
	SessionStoreTableName string `json:"sessionStoreTableName"`

	// Sender Email Address
	SenderEmailAddress string `json:"senderEmailAddress"`

	AllowedOriginsCommaSeparated string   `json:"allowedOriginsCommaSeparated"`
	AllowedOrigins               []string `json:"-"`

	CorporateConsoleURL   string `json:"corporateConsoleURL"`
	CorporateConsoleV2URL string `json:"corporateConsoleV2URL"`

	OrgLensURL string `json:"orgLensURL"`

	CLAContributorv2Base string `json:"cla-contributor-v2-base"`
	ClaAPIV4Base         string `json:"cla_api_v4_base"`

	// SNSEventTopic the topic ARN for events
	SNSEventTopicARN string `json:"snsEventTopicARN"`

	// S3 bucket to store signatures
	SignatureFilesBucket string `json:"signatureFilesBucket"`

	// LF Group
	LFGroup LFGroup `json:"lf_group"`

	// CLAV1ApiURL is api url of v1. it is used in v2 sign service
	ClaV1ApiURL string `json:"cla_v1_api_url"`

	// CLALandingPage
	CLALandingPage string `json:"cla_landing_page"`

	// CLALogoURL easyCLA bot LOGO url
	CLALogoURL string `json:"cla_logo_url"`

	// AcsAPIKey is api key of the acs
	AcsAPIKey string `json:"acs_api_key"`

	// ACSDirectCLARolesEnabled switches CLA-role operations to ACS independently of company creation.
	ACSDirectCLARolesEnabled bool `json:"acs_direct_cla_roles_enabled"`

	// LFXPortalURL is url of the LFX UI for the particular environment
	LFXPortalURL string `json:"lfx_portal_url"`

	// MetricsReport has the transport config to send the metrics data
	MetricsReport MetricsReport `json:"metrics_report"`

	// DocuSignPrivateKey is the private key for the DocuSign API
	DocuSignPrivateKey string `json:"docuSignPrivateKey"`

	// SSS holds the Sanctions Screening Service client configuration
	SSS SSS `json:"sss"`

	// SelfServe holds the LFX Self Serve trusted-caller configuration
	SelfServe SelfServe `json:"self_serve"`

	// MemberService holds the LFX v2 member-service client configuration (org import tool only)
	MemberService MemberService `json:"member_service"`
}

// MemberService holds the LFX v2 member-service configuration used by the org import tool to
// register organizations as B2B orgs. It reuses the shared Auth0Platform M2M credentials; only the
// base URL (cla-member-service-base-url-{stage}) and audience (cla-member-service-auth0-audience-{stage})
// are configured here, both optional: when empty the register route is unavailable.
type MemberService struct {
	BaseURL  string `json:"base_url"`
	Audience string `json:"audience"`
	// CLAAdminsEnabled (cla-member-service-cla-admins-enabled-{stage} = true) switches on the CLA-manager
	// publisher of the signatures stream and the org_import cla-admins --apply (lfx-self-serve#4435)
	CLAAdminsEnabled bool `json:"cla_admins_enabled"`
	// CLAAdminsFlagError is why that flag could not be read or parsed (runtime only); only the publisher paths act on it
	CLAAdminsFlagError string `json:"-"`
	// CreateCompanyEnabled (cla-member-service-create-company-enabled-{stage} = true) creates v4 companies through
	// member-service find-or-create (lfx-self-serve#4992); off, missing or unreadable keeps the Organization Service path
	CreateCompanyEnabled bool `json:"create_company_enabled"`
	// ReadOrgEnabled (cla-member-service-read-org-enabled-{stage} = true) reads organizations from member-service
	// (lfx-self-serve#6693); off, missing or unreadable keeps the Organization Service path
	ReadOrgEnabled bool `json:"read_org_enabled"`
	// CatalogueSearchEnabled (cla-catalogue-search-enabled-{stage} = true) searches organizations in the Salesforce B2B
	// catalogue (lfx-self-serve#3795); off, missing or unreadable keeps the Organization Service path
	CatalogueSearchEnabled bool `json:"catalogue_search_enabled"`
}

// SelfServe holds the LFX Self Serve trusted-caller configuration: the Auth0 azp (client ID)
// values whose caller-supplied identity list the My CLAs endpoints accept as authorized
type SelfServe struct {
	TrustedClientIDs []string `json:"trusted_client_ids"`
	// FirstManagerClientIDs are the Auth0 azp values allowed to add the first CLA Manager to a CCLA with none
	FirstManagerClientIDs []string `json:"first_manager_client_ids"`
}

// Auth0 model
type Auth0 struct {
	Domain        string `json:"auth0-domain"`
	ClientID      string `json:"auth0-clientId"`
	UsernameClaim string `json:"auth0-username-claim"`
	Algorithm     string `json:"auth0-algorithm"`
}

// Auth0Platform model
type Auth0Platform struct {
	ClientID     string `json:"auth0-clientId"`
	ClientSecret string `json:"auth0-clientSecret"`
	Audience     string `json:"audience"`
	URL          string `json:"url"`
}

// SSS holds the Sanctions Screening Service client configuration. The SSS
// integration reuses the shared LFX platform M2M (Auth0Platform) credentials,
// so only the SSS-specific base URL and audience are configured here.
//
// Sanctions screening is required by policy in deployed environments - these
// values are only loaded leniently (see config/ssm.go) so the SSM parameters
// can be provisioned before the feature is switched on. Whether a missing
// configuration is tolerated (no-op) or fatal must be enforced by the caller
// per stage; it must NOT be silently skipped in dev/staging/prod.
type SSS struct {
	// BaseURL is the SSS host root WITHOUT the /api/v1 suffix - the client
	// appends /api/v1/organizations/status itself (e.g.
	// https://sanctions-screening.dev.v2.cluster.linuxfound.info)
	BaseURL string `json:"base_url"`
	// Audience is the Auth0 resource-server identifier for SSS, including any
	// trailing slash - it must match the auth0-terraform resource server
	// identifier exactly (e.g.
	// https://sanctions-screening.dev.v2.cluster.linuxfound.info/)
	Audience string `json:"audience"`
	// Required is a flag controlling whether SSS screening is required or optional.
	// When true, any SSS errors (unavailable, timeout, config errors, or missing domain)
	// will block the operation. When false, SSS errors are logged but do not block.
	// This flag is loaded from the SSM parameter cla-sss-required-{stage}.
	Required bool `json:"required"`
	// Enabled is the SSS kill switch (cla-sss-enabled-{stage}, default true): when false,
	// checkCompanyCompliance skips the live SSS check; persisted is_sanctioned still blocks elsewhere.
	Enabled   bool   `json:"enabled"`
	ReadError string `json:"-"`
}

// Docraptor model
type Docraptor struct {
	APIKey   string `json:"apiKey"`
	TestMode bool   `json:"testMode"`
}

// LFGroup contains LF LDAP group access information
type LFGroup struct {
	ClientURL    string `json:"client_url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
}

// AWS model
type AWS struct {
	Region string `json:"region"`
}

// GitHub model
type GitHub struct {
	ClientID                       string `json:"clientId"`
	ClientSecret                   string `json:"clientSecret"`
	AccessToken                    string `json:"accessToken"`
	AppID                          int    `json:"app_id"`
	AppPrivateKey                  string `json:"app_private_key"`
	TestOrganization               string `json:"test_organization"`
	TestOrganizationInstallationID string `json:"test_organization_installation_id"`
	TestRepository                 string `json:"test_repository"`
	TestRepositoryID               string `json:"test_repository_id"`
}

// Gitlab config data model
type Gitlab struct {
	AppClientID     string `json:"app_client_id"`
	AppClientSecret string `json:"app_client_secret"`
	AppPrivateKey   string `json:"app_client_private_key"`
	RedirectURI     string `json:"app_redirect_uri"`
	WebHookURI      string `json:"app_web_hook_uri"`
}

// MetricsReport keeps the config needed to send the metrics data report
type MetricsReport struct {
	AwsSQSRegion   string `json:"aws_sqs_region"`
	AwsSQSQueueURL string `json:"aws_sqs_queue_url"`
	Enabled        bool   `json:"metrics_reporting_enabled"`
}

// GetConfig returns the current EasyCLA configuration
func GetConfig() Config {
	return easyCLAConfig
}

// LoadConfig loads the configuration
func LoadConfig(configFilePath string, awsSession *session.Session, awsStage string) (Config, error) {
	var err error

	if configFilePath != "" {
		// Read from local env.jso
		log.Info("Loading local config...")
		easyCLAConfig, err = loadLocalConfig(configFilePath)

	} else if awsSession != nil {
		// Read from SSM
		log.Info("Loading SSM config...")
		easyCLAConfig, err = loadSSMConfig(awsSession, awsStage)

	} else {
		return Config{}, errors.New("config not found")
	}

	if err != nil {
		return Config{}, err
	}

	// Convert the allowed origins into an array of values
	easyCLAConfig.AllowedOrigins = strings.Split(easyCLAConfig.AllowedOriginsCommaSeparated, ",")

	return easyCLAConfig, nil
}
