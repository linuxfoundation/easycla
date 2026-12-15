// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/ssm"
)

// configLookupResponse is a channel response model for the configuration lookup
type configLookupResponse struct {
	key   string
	value string
}

const ssmBatchSize = 10

type ssmParameterReader interface {
	GetParameter(*ssm.GetParameterInput) (*ssm.GetParameterOutput, error)
}

// batchedParameters answers GetParameter from GetParameters results, a name its batch did not deliver is read on its own
type batchedParameters struct {
	client   *ssm.SSM
	found    map[string]*ssm.Parameter
	notFound map[string]bool
}

func ssmParameterName(name string) string {
	return strings.TrimPrefix(name, "/")
}

// loadBatchedParameters reads the names 10 per call instead of one call per name (easycla#5311)
func loadBatchedParameters(client *ssm.SSM, names []string, f logrus.Fields) *batchedParameters {
	batched := &batchedParameters{client: client, found: map[string]*ssm.Parameter{}, notFound: map[string]bool{}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for start := 0; start < len(names); start += ssmBatchSize {
		batch := names[start:min(start+ssmBatchSize, len(names))]
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := client.GetParameters(&ssm.GetParametersInput{
				Names:          aws.StringSlice(batch),
				WithDecryption: aws.Bool(false),
			})
			if err != nil {
				log.WithFields(f).WithError(err).Warnf("unable to read %d SSM parameters in one call - reading them one by one", len(batch))
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, parameter := range out.Parameters {
				if parameter != nil && parameter.Name != nil && parameter.Value != nil {
					batched.found[ssmParameterName(*parameter.Name)] = parameter
				}
			}
			for _, name := range out.InvalidParameters {
				if name != nil {
					batched.notFound[ssmParameterName(*name)] = true
				}
			}
		}()
	}
	wg.Wait()
	return batched
}

func (b *batchedParameters) GetParameter(input *ssm.GetParameterInput) (*ssm.GetParameterOutput, error) {
	name := ssmParameterName(aws.StringValue(input.Name))
	if parameter, ok := b.found[name]; ok {
		return &ssm.GetParameterOutput{Parameter: parameter}, nil
	}
	if b.notFound[name] {
		return nil, awserr.New(ssm.ErrCodeParameterNotFound, fmt.Sprintf("parameter %s not found", name), nil)
	}
	return b.client.GetParameter(input)
}

func optionalSSMKeys(stage string) []string {
	return []string{
		fmt.Sprintf("cla-sss-base-url-%s", stage),
		fmt.Sprintf("cla-sss-auth0-audience-%s", stage),
		fmt.Sprintf("cla-sss-required-%s", stage),
		fmt.Sprintf("cla-sss-enabled-%s", stage),
		fmt.Sprintf("cla-ss-trusted-client-ids-%s", stage),
		fmt.Sprintf("cla-ss-first-manager-client-ids-%s", stage),
		fmt.Sprintf("cla-member-service-base-url-%s", stage),
		fmt.Sprintf("cla-member-service-auth0-audience-%s", stage),
		fmt.Sprintf("cla-org-lens-base-%s", stage),
		fmt.Sprintf("cla-member-service-cla-admins-enabled-%s", stage),
		fmt.Sprintf("cla-member-service-create-company-enabled-%s", stage),
		fmt.Sprintf("cla-acs-direct-roles-enabled-%s", stage),
		fmt.Sprintf("cla-member-service-read-org-enabled-%s", stage),
		fmt.Sprintf("cla-catalogue-search-enabled-%s", stage),
	}
}

// getSSMString is a generic routine to fetch the specified key value
func getSSMString(ssmClient ssmParameterReader, key string) (string, error) {
	value, err := ssmClient.GetParameter(&ssm.GetParameterInput{
		Name:           aws.String(key),
		WithDecryption: aws.Bool(false),
	})
	if err != nil {
		log.Warnf("unable to read SSM parameter %s - error: %+v", key, err)
		return "", err
	}

	return strings.TrimSpace(*value.Parameter.Value), nil
}

// loadSSMConfig fetches all the configuration values and populates the response Config model
func loadSSMConfig(awsSession *session.Session, stage string) (Config, error) { //nolint
	f := logrus.Fields{
		"functionName": "loadSSMConfig",
		"stage":        stage,
	}
	config := Config{}
	config.SignatureQueryDefaultValue = "all"

	ssmAPI := ssm.New(awsSession)

	// AWS Region
	config.AWS.Region = *awsSession.Config.Region

	// A channel for the responses from the go routines
	responseChannel := make(chan configLookupResponse)

	// Our list of keys to lookup
	ssmKeys := []string{
		fmt.Sprintf("cla-auth0-domain-%s", stage),
		fmt.Sprintf("cla-auth0-clientId-%s", stage),
		fmt.Sprintf("cla-auth0-username-claim-%s", stage),
		fmt.Sprintf("cla-auth0-algorithm-%s", stage),
		fmt.Sprintf("cla-gh-oauth-client-id-go-backend-%s", stage),
		fmt.Sprintf("cla-gh-oauth-secret-go-backend-%s", stage),
		fmt.Sprintf("cla-gh-access-token-%s", stage),
		fmt.Sprintf("cla-gh-app-id-%s", stage),
		fmt.Sprintf("cla-gh-app-private-key-%s", stage),
		fmt.Sprintf("cla-gh-test-organization-%s", stage),
		fmt.Sprintf("cla-gh-test-organization-installation-id-%s", stage),
		fmt.Sprintf("cla-gh-test-repository-%s", stage),
		fmt.Sprintf("cla-gh-test-repository-id-%s", stage),
		//fmt.Sprintf("cla-gitlab-oauth-secret-go-backend-%s", stage),
		fmt.Sprintf("cla-gitlab-app-id-%s", stage),
		fmt.Sprintf("cla-gitlab-app-secret-%s", stage),
		fmt.Sprintf("cla-gitlab-app-private-key-%s", stage),
		fmt.Sprintf("cla-gitlab-app-redirect-uri-%s", stage),
		fmt.Sprintf("cla-gitlab-app-web-hook-uri-%s", stage),
		fmt.Sprintf("cla-corporate-base-%s", stage),

		fmt.Sprintf("cla-corporate-v2-base-%s", stage),
		fmt.Sprintf("cla-contributor-v2-base-%s", stage),
		fmt.Sprintf("cla-doc-raptor-api-key-%s", stage),
		fmt.Sprintf("cla-session-store-table-%s", stage),
		fmt.Sprintf("cla-ses-sender-email-address-%s", stage),
		fmt.Sprintf("cla-allowed-origins-%s", stage),
		fmt.Sprintf("cla-sns-event-topic-arn-%s", stage),
		fmt.Sprintf("cla-signature-files-bucket-%s", stage),
		fmt.Sprintf("cla-auth0-platform-client-id-%s", stage),
		fmt.Sprintf("cla-auth0-platform-client-secret-%s", stage),
		fmt.Sprintf("cla-auth0-platform-audience-%s", stage),
		fmt.Sprintf("cla-auth0-platform-url-%s", stage),
		fmt.Sprintf("cla-auth0-platform-api-gw-%s", stage),
		fmt.Sprintf("cla-lf-group-client-id-%s", stage),
		fmt.Sprintf("cla-lf-group-client-secret-%s", stage),
		fmt.Sprintf("cla-lf-group-client-url-%s", stage),
		fmt.Sprintf("cla-lf-group-refresh-token-%s", stage),
		fmt.Sprintf("cla-v1-api-url-%s", stage),
		fmt.Sprintf("cla-acs-api-key-%s", stage),
		fmt.Sprintf("cla-lfx-portal-url-%s", stage),
		fmt.Sprintf("cla-lfx-metrics-report-sqs-region-%s", stage),
		fmt.Sprintf("cla-lfx-metrics-report-sqs-url-%s", stage),
		fmt.Sprintf("cla-lfx-metrics-report-enabled-%s", stage),
		fmt.Sprintf("cla-enable-services-for-parent-%s", stage),
		fmt.Sprintf("cla-signature-query-default-%s", stage),
		fmt.Sprintf("cla-platform-api-gw-%s", stage),
		fmt.Sprintf("cla-api-v4-base-%s", stage),
		fmt.Sprintf("cla-landing-page-%s", stage),
		fmt.Sprintf("cla-logo-url-%s", stage),
		fmt.Sprintf("cla-docusign-private-key-%s", stage),
	}

	ssmClient := loadBatchedParameters(ssmAPI, append(optionalSSMKeys(stage), ssmKeys...), f)

	// For each key to lookup
	for _, key := range ssmKeys {
		// Create a go routine to this concurrently
		go func(theKey string) {
			theValue, err := getSSMString(ssmClient, theKey)
			if err != nil {
				log.WithFields(f).WithError(err).Fatalf("error looking up key: %s", theKey)
			}
			// Send the response back through the channel
			responseChannel <- configLookupResponse{
				key:   theKey,
				value: theValue,
			}
		}(key)
	}

	for i := 0; i < len(ssmKeys); i++ {
		resp := <-responseChannel
		switch resp.key {
		case fmt.Sprintf("cla-auth0-domain-%s", stage):
			config.Auth0.Domain = resp.value
		case fmt.Sprintf("cla-auth0-clientId-%s", stage):
			config.Auth0.ClientID = resp.value
		case fmt.Sprintf("cla-auth0-username-claim-%s", stage):
			config.Auth0.UsernameClaim = resp.value
		case fmt.Sprintf("cla-auth0-algorithm-%s", stage):
			config.Auth0.Algorithm = resp.value
		case fmt.Sprintf("cla-gh-oauth-client-id-go-backend-%s", stage):
			config.GitHub.ClientID = resp.value
		case fmt.Sprintf("cla-gh-oauth-secret-go-backend-%s", stage):
			config.GitHub.ClientSecret = resp.value
		case fmt.Sprintf("cla-gh-access-token-%s", stage):
			config.GitHub.AccessToken = resp.value
		case fmt.Sprintf("cla-gh-app-id-%s", stage):
			githubAppID, err := strconv.Atoi(resp.value)
			if err != nil {
				errMsg := fmt.Sprintf("invalid value of key: %s", fmt.Sprintf("cla-gh-app-id-%s", stage))
				log.WithFields(f).WithError(err).Fatal(errMsg)
			}
			config.GitHub.AppID = githubAppID
		case fmt.Sprintf("cla-gh-app-private-key-%s", stage):
			config.GitHub.AppPrivateKey = resp.value
		case fmt.Sprintf("cla-gh-test-organization-%s", stage):
			config.GitHub.TestOrganization = resp.value
		case fmt.Sprintf("cla-gh-test-organization-installation-id-%s", stage):
			config.GitHub.TestOrganizationInstallationID = resp.value
		case fmt.Sprintf("cla-gh-test-repository-%s", stage):
			config.GitHub.TestRepository = resp.value
		case fmt.Sprintf("cla-gh-test-repository-id-%s", stage):
			config.GitHub.TestRepositoryID = resp.value

		//	gitlab ssm
		case fmt.Sprintf("cla-gitlab-app-id-%s", stage):
			config.Gitlab.AppClientID = resp.value
			// DEBUG
			log.WithFields(f).Debugf("CLA GitLab App ID: %d characters", len(resp.value))
		case fmt.Sprintf("cla-gitlab-app-secret-%s", stage):
			config.Gitlab.AppClientSecret = resp.value
			// DEBUG
			log.WithFields(f).Debugf("CLA GitLab App Secret: %d characters", len(resp.value))
		case fmt.Sprintf("cla-gitlab-app-private-key-%s", stage):
			config.Gitlab.AppPrivateKey = resp.value
			// DEBUG
			log.WithFields(f).Debugf("CLA GitLab App Private Key: %d characters", len(resp.value))
		case fmt.Sprintf("cla-gitlab-app-redirect-uri-%s", stage):
			config.Gitlab.RedirectURI = resp.value
		case fmt.Sprintf("cla-gitlab-app-web-hook-uri-%s", stage):
			config.Gitlab.WebHookURI = resp.value
		case fmt.Sprintf("cla-contributor-v2-base-%s", stage):
			config.CLAContributorv2Base = resp.value
		case fmt.Sprintf("cla-api-v4-base-%s", stage):
			config.ClaAPIV4Base = resp.value
		case fmt.Sprintf("cla-landing-page-%s", stage):
			config.CLALandingPage = resp.value
		case fmt.Sprintf("cla-logo-url-%s", stage):
			config.CLALogoURL = resp.value
		case fmt.Sprintf("cla-corporate-base-%s", stage):
			config.CorporateConsoleURL = resp.value

		case fmt.Sprintf("cla-corporate-v2-base-%s", stage):
			config.CorporateConsoleV2URL = resp.value
		case fmt.Sprintf("cla-doc-raptor-api-key-%s", stage):
			config.Docraptor.APIKey = resp.value
			// Docraptor adds a watermark for generated PDFs that have the test mode flag set to true
			// We don't want a bunch of test documents generated in DEV to count against our quota, so we generally
			// set this flag to true for DEV, false for STAGING and PROD
			// Commenting this out for now as we are evaluating various templates and QA is unable to verify with the
			// watermark.  Restore this to just staging and prod after the testing phase is done.
			config.Docraptor.TestMode = stage == "dev"
			//config.Docraptor.TestMode = false // disable test mode while we evaluate various templates
		case fmt.Sprintf("cla-session-store-table-%s", stage):
			config.SessionStoreTableName = resp.value
		case fmt.Sprintf("cla-ses-sender-email-address-%s", stage):
			config.SenderEmailAddress = resp.value
		case fmt.Sprintf("cla-allowed-origins-%s", stage):
			config.AllowedOriginsCommaSeparated = resp.value
		case fmt.Sprintf("cla-sns-event-topic-arn-%s", stage):
			config.SNSEventTopicARN = resp.value
		case fmt.Sprintf("cla-signature-files-bucket-%s", stage):
			config.SignatureFilesBucket = resp.value
		case fmt.Sprintf("cla-auth0-platform-client-id-%s", stage):
			config.Auth0Platform.ClientID = resp.value
		case fmt.Sprintf("cla-auth0-platform-client-secret-%s", stage):
			config.Auth0Platform.ClientSecret = resp.value
		case fmt.Sprintf("cla-auth0-platform-audience-%s", stage):
			config.Auth0Platform.Audience = resp.value
		case fmt.Sprintf("cla-auth0-platform-url-%s", stage):
			config.Auth0Platform.URL = resp.value
		case fmt.Sprintf("cla-auth0-platform-api-gw-%s", stage):
			config.APIGatewayURL = resp.value
		case fmt.Sprintf("cla-platform-api-gw-%s", stage):
			config.PlatformAPIGatewayURL = resp.value
		case fmt.Sprintf("cla-lf-group-client-id-%s", stage):
			config.LFGroup.ClientID = resp.value
		case fmt.Sprintf("cla-lf-group-client-secret-%s", stage):
			config.LFGroup.ClientSecret = resp.value
		case fmt.Sprintf("cla-lf-group-client-url-%s", stage):
			config.LFGroup.ClientURL = resp.value
		case fmt.Sprintf("cla-lf-group-refresh-token-%s", stage):
			config.LFGroup.RefreshToken = resp.value
		case fmt.Sprintf("cla-v1-api-url-%s", stage):
			config.ClaV1ApiURL = resp.value
		case fmt.Sprintf("cla-acs-api-key-%s", stage):
			config.AcsAPIKey = resp.value
		case fmt.Sprintf("cla-lfx-portal-url-%s", stage):
			config.LFXPortalURL = resp.value
		case fmt.Sprintf("cla-lfx-metrics-report-sqs-region-%s", stage):
			config.MetricsReport.AwsSQSRegion = resp.value
		case fmt.Sprintf("cla-lfx-metrics-report-sqs-url-%s", stage):
			config.MetricsReport.AwsSQSQueueURL = resp.value
		case fmt.Sprintf("cla-lfx-metrics-report-enabled-%s", stage):
			boolVal, err := strconv.ParseBool(resp.value)
			if err != nil {
				log.WithFields(f).WithError(err).Warnf("unable to convert %s value to a boolean - setting value to false in the configuration",
					fmt.Sprintf("cla-lfx-metrics-report-enabled-%s", stage))
				config.MetricsReport.Enabled = false
			} else {
				config.MetricsReport.Enabled = boolVal
			}
		case fmt.Sprintf("cla-enable-services-for-parent-%s", stage):
			boolVal, err := strconv.ParseBool(resp.value)
			if err != nil {
				log.WithFields(f).WithError(err).Warnf("unable to convert %s value to a boolean - setting value to false in the configuration",
					fmt.Sprintf("cla-enable-services-for-parent-%s", stage))
				config.EnableCLAServiceForParent = false
			} else {
				config.EnableCLAServiceForParent = boolVal
			}
		case fmt.Sprintf("cla-signature-query-default-%s", stage):
			if resp.value == "" {
				config.SignatureQueryDefault = config.SignatureQueryDefaultValue
			} else {
				config.SignatureQueryDefault = resp.value
			}
		case fmt.Sprintf("cla-docusign-private-key-%s", stage):
			config.DocuSignPrivateKey = resp.value
		}
	}

	// Missing SSS keys keep the rollout defaults; an unreadable policy must not
	// be mistaken for an absent one.
	if err := loadOptionalSSSConfig(ssmClient, stage, &config, f); err != nil {
		log.WithFields(f).WithError(err).Error("SSS configuration unreadable")
		config.SSS = SSS{ReadError: err.Error()}
	}

	loadOptionalSelfServeConfig(ssmClient, stage, &config, f)

	config.MemberService.BaseURL = getOptionalSSMString(ssmClient, fmt.Sprintf("cla-member-service-base-url-%s", stage), f)
	config.MemberService.Audience = getOptionalSSMString(ssmClient, fmt.Sprintf("cla-member-service-auth0-audience-%s", stage), f)

	config.OrgLensURL = getOptionalSSMString(ssmClient, fmt.Sprintf("cla-org-lens-base-%s", stage), f)
	loadCLAAdminsFlag(ssmClient, stage, &config, f)
	loadCreateCompanyFlag(ssmClient, stage, &config, f)
	loadACSDirectRolesFlag(ssmClient, stage, &config, f)
	loadReadOrgFlag(ssmClient, stage, &config, f)
	loadCatalogueSearchFlag(ssmClient, stage, &config, f)

	return config, nil
}

// loadOptionalSelfServeConfig fetches the comma-separated allow-lists of trusted LFX Self Serve
// Auth0 client IDs without aborting startup when a key is missing, so each SSM parameter can
// be provisioned independently of this code being deployed. The first-manager list is separate
// so enabling that route does not also switch My CLAs and Self Serve signing to trusted mode.
func loadOptionalSelfServeConfig(ssmClient ssmParameterReader, stage string, config *Config, f logrus.Fields) {
	config.SelfServe.TrustedClientIDs = loadOptionalClientIDs(ssmClient, fmt.Sprintf("cla-ss-trusted-client-ids-%s", stage), f)
	config.SelfServe.FirstManagerClientIDs = loadOptionalClientIDs(ssmClient, fmt.Sprintf("cla-ss-first-manager-client-ids-%s", stage), f)
}

func loadOptionalClientIDs(ssmClient ssmParameterReader, key string, f logrus.Fields) []string {
	out, err := ssmClient.GetParameter(&ssm.GetParameterInput{
		Name:           aws.String(key),
		WithDecryption: aws.Bool(false),
	})
	if err != nil {
		if isParameterNotFound(err) {
			log.WithFields(f).Debugf("optional SSM key %s not provisioned - no Self Serve caller is trusted until it is set", key)
		} else {
			// no caller is trusted, which is the pre-hardening posture, so this degrades rather
			// than aborting every lambda that loads config
			log.WithFields(f).WithError(err).Warnf("unable to read the SSM key %s - the trusted Self Serve caller path stays disabled", key)
		}
		return nil
	}
	if out.Parameter == nil || out.Parameter.Value == nil {
		return nil
	}

	clientIDs := parseTrustedClientIDs(*out.Parameter.Value)
	log.WithFields(f).Debugf("loaded %d trusted Self Serve client ID(s) from the SSM key %s", len(clientIDs), key)
	return clientIDs
}

func isParameterNotFound(err error) bool {
	var aerr awserr.Error
	if errors.As(err, &aerr) {
		return aerr.Code() == ssm.ErrCodeParameterNotFound
	}
	return false
}

func parseTrustedClientIDs(value string) []string {
	var clientIDs []string
	for _, clientID := range strings.Split(value, ",") {
		if clientID = strings.TrimSpace(clientID); clientID != "" {
			clientIDs = append(clientIDs, clientID)
		}
	}
	return clientIDs
}

// loadOptionalSSSConfig fetches the SSS keys without aborting startup when they
// are missing, so the SSM parameters can be provisioned before the feature is
// switched on. A stage that requires SSS must reject an empty configuration at
// the call site rather than silently skipping the screening check.
func loadOptionalSSSConfig(ssmClient ssmParameterReader, stage string, config *Config, f logrus.Fields) error {
	keys := []string{
		fmt.Sprintf("cla-sss-base-url-%s", stage),
		fmt.Sprintf("cla-sss-auth0-audience-%s", stage),
		fmt.Sprintf("cla-sss-required-%s", stage),
		fmt.Sprintf("cla-sss-enabled-%s", stage),
	}
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		out, err := ssmClient.GetParameter(&ssm.GetParameterInput{
			Name:           aws.String(key),
			WithDecryption: aws.Bool(false),
		})
		if err != nil {
			if isParameterNotFound(err) {
				log.WithFields(f).Debugf("optional SSM key %s not provisioned", key)
				continue
			}
			return fmt.Errorf("unable to read SSS parameter %s: %w", key, err)
		}
		if out == nil || out.Parameter == nil || out.Parameter.Value == nil {
			return fmt.Errorf("SSM returned an incomplete SSS parameter %s", key)
		}
		values[key] = strings.TrimSpace(*out.Parameter.Value)
	}
	boolValue := func(key string, fallback bool) bool {
		value, ok := values[key]
		if !ok {
			return fallback
		}
		parsed, parseErr := strconv.ParseBool(value)
		if parseErr != nil {
			log.WithFields(f).WithError(parseErr).Warnf("unable to parse optional SSM key %s as boolean - using default value %t", key, fallback)
			return fallback
		}
		return parsed
	}
	config.SSS = SSS{
		BaseURL:  values[keys[0]],
		Audience: values[keys[1]],
		Required: boolValue(keys[2], false),
		Enabled:  boolValue(keys[3], true),
	}
	return nil
}

// getOptionalSSMString fetches a parameter that may legitimately be absent while
// the feature is being rolled out. It logs exactly once: a missing parameter is
// reported at debug (an expected, benign state), while any other failure - IAM,
// throttling, etc. - is reported as a warning with the underlying error so it is
// not silently misattributed to "not set". Returns "" when the value is unreadable.
// loadCLAAdminsFlag reads the publisher switch: a missing parameter is off; an unreadable or malformed one is
// recorded in CLAAdminsFlagError for the publisher paths to refuse, without failing every other binary
func loadCLAAdminsFlag(ssmClient ssmParameterReader, stage string, config *Config, f logrus.Fields) {
	enabled, err := getOptionalSSMBool(ssmClient, fmt.Sprintf("cla-member-service-cla-admins-enabled-%s", stage), f)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("CLA-manager publisher flag unreadable - its consumers fail closed")
		config.MemberService.CLAAdminsFlagError = err.Error()
	}
	config.MemberService.CLAAdminsEnabled = enabled
}

// loadCreateCompanyFlag reads the create-company switch: a missing, unreadable or malformed parameter keeps it off
func loadCreateCompanyFlag(ssmClient ssmParameterReader, stage string, config *Config, f logrus.Fields) {
	enabled, err := getOptionalSSMBool(ssmClient, fmt.Sprintf("cla-member-service-create-company-enabled-%s", stage), f)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("create-company switch unreadable - keeping the Organization Service path")
		return
	}
	config.MemberService.CreateCompanyEnabled = enabled
}

func loadACSDirectRolesFlag(ssmClient ssmParameterReader, stage string, config *Config, f logrus.Fields) {
	enabled, err := getOptionalSSMBool(ssmClient, fmt.Sprintf("cla-acs-direct-roles-enabled-%s", stage), f)
	config.ACSDirectCLARolesEnabled = enabled
	if err != nil {
		log.WithFields(f).WithError(err).Warn("ACS-direct roles switch unreadable - keeping the Organization Service path")
	}
}

// loadReadOrgFlag reads the organization-read switch: a missing, unreadable or malformed parameter keeps it off
func loadReadOrgFlag(ssmClient ssmParameterReader, stage string, config *Config, f logrus.Fields) {
	enabled, err := getOptionalSSMBool(ssmClient, fmt.Sprintf("cla-member-service-read-org-enabled-%s", stage), f)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("organization-read switch unreadable - keeping the Organization Service path")
		return
	}
	config.MemberService.ReadOrgEnabled = enabled
}

// loadCatalogueSearchFlag reads the organization-search switch: a missing, unreadable or malformed parameter keeps it off
func loadCatalogueSearchFlag(ssmClient ssmParameterReader, stage string, config *Config, f logrus.Fields) {
	enabled, err := getOptionalSSMBool(ssmClient, fmt.Sprintf("cla-catalogue-search-enabled-%s", stage), f)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("organization-search switch unreadable - keeping the Organization Service path")
		return
	}
	config.MemberService.CatalogueSearchEnabled = enabled
}

// getOptionalSSMBool reads an optional flag: a missing parameter is false, any other read failure is an error so
// a worker never starts with the feature silently off
func getOptionalSSMBool(ssmClient ssmParameterReader, key string, f logrus.Fields) (bool, error) {
	out, err := ssmClient.GetParameter(&ssm.GetParameterInput{
		Name:           aws.String(key),
		WithDecryption: aws.Bool(false),
	})
	if err != nil {
		if isParameterNotFound(err) {
			log.WithFields(f).Debugf("optional SSM key %s not provisioned - the feature depending on it stays disabled until it is set", key)
			return false, nil
		}
		return false, fmt.Errorf("unable to read optional SSM key %s: %w", key, err)
	}
	if out == nil || out.Parameter == nil || out.Parameter.Value == nil {
		return false, fmt.Errorf("incomplete response for optional SSM key %s", key)
	}
	value := strings.ToLower(strings.TrimSpace(*out.Parameter.Value))
	enabled, parseErr := strconv.ParseBool(value)
	if parseErr != nil || strconv.FormatBool(enabled) != value {
		return false, fmt.Errorf("optional SSM key %s must be true or false", key)
	}
	return enabled, nil
}

func getOptionalSSMString(ssmClient ssmParameterReader, key string, f logrus.Fields) string {
	out, err := ssmClient.GetParameter(&ssm.GetParameterInput{
		Name:           aws.String(key),
		WithDecryption: aws.Bool(false),
	})
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok && aerr.Code() == ssm.ErrCodeParameterNotFound {
			log.WithFields(f).Debugf("optional SSM key %s not provisioned - the feature depending on it stays disabled until it is set", key)
		} else {
			log.WithFields(f).WithError(err).Warnf("unable to read optional SSM key %s - the feature depending on it stays disabled", key)
		}
		return ""
	}

	return strings.TrimSpace(*out.Parameter.Value)
}
