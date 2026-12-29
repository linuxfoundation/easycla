// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package signatures

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"

	"github.com/sirupsen/logrus"

	"github.com/linuxfoundation/easycla/cla-backend-go/users"

	"github.com/linuxfoundation/easycla/cla-backend-go/utils"

	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/restapi/operations/signatures"

	"github.com/linuxfoundation/easycla/cla-backend-go/company"
	"github.com/linuxfoundation/easycla/cla-backend-go/events"
	"github.com/linuxfoundation/easycla/cla-backend-go/gerrits"
	"github.com/linuxfoundation/easycla/cla-backend-go/github"
	"github.com/linuxfoundation/easycla/cla-backend-go/github_organizations"
	"github.com/linuxfoundation/easycla/cla-backend-go/repositories"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/approvals"

	"github.com/aws/aws-sdk-go/service/dynamodb/dynamodbattribute"

	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/dynamodb"
	"github.com/aws/aws-sdk-go/service/dynamodb/expression"
)

// constants
const (
	LoadACLDetails                                 = true
	DontLoadACLDetails                             = false
	SignatureProjectIDIndex                        = "project-signature-index"
	SignatureProjectDateIDIndex                    = "project-signature-date-index"
	SignatureProjectReferenceIndex                 = "signature-project-reference-index"
	SignatureProjectIDSigTypeSignedApprovedIDIndex = "signature-project-id-sigtype-signed-approved-id-index"
	SignatureProjectIDTypeIndex                    = "signature-project-id-type-index"
	SignatureReferenceIndex                        = "reference-signature-index"
	SignatureReferenceSearchIndex                  = "reference-signature-search-index"

	HugePageSize    = 10000
	DefaultPageSize = 100
	BigPageSize     = 500
)

// SignatureRepository interface defines the functions for the the signature repository
type SignatureRepository interface {
	GetGithubOrganizationsFromApprovalList(ctx context.Context, signatureID string) ([]models.GithubOrg, error)
	AddGithubOrganizationToApprovalList(ctx context.Context, signatureID, githubOrganizationID, lfUsername string) ([]models.GithubOrg, error)
	DeleteGithubOrganizationFromApprovalList(ctx context.Context, signatureID, githubOrganizationID, lfUsername string) ([]models.GithubOrg, error)
	ValidateProjectRecord(ctx context.Context, signatureID, note string) error
	ValidateProjectRecordUnlessInvalidated(ctx context.Context, signatureID, note string) error
	InvalidateProjectRecord(ctx context.Context, signatureID, note string) error
	InvalidateProjectRecordWithMetadata(ctx context.Context, signatureID, note string, metadata *InvalidationMetadata) error
	ReinvalidateProjectRecordWithMetadata(ctx context.Context, existing *ItemSignature, note string, metadata *InvalidationMetadata) error
	GetRemovalInvalidatedEmployeeSignatures(ctx context.Context, companyID, claGroupID string) ([]*ItemSignature, error)
	RestoreRemovalInvalidatedEmployeeSignature(ctx context.Context, snapshot *ItemSignature, note string) (bool, error)
	UpdateEnvelopeDetails(ctx context.Context, signatureID, envelopeID string, signURL *string) (*models.Signature, error)
	CreateSignature(ctx context.Context, signature *ItemSignature) error
	UpdateSignature(ctx context.Context, signatureID string, updates map[string]interface{}) error
	SaveOrUpdateSignature(ctx context.Context, signature *ItemSignature) error

	GetSignature(ctx context.Context, signatureID string) (*models.Signature, error)
	GetItemSignature(ctx context.Context, signatureID string) (*ItemSignature, error)
	GetItemSignatureConsistent(ctx context.Context, signatureID string) (*ItemSignature, error)
	GetActivePullRequestMetadata(ctx context.Context, gitHubAuthorUsername, gitHubAuthorEmail string) (*ActivePullRequest, error)
	GetIndividualSignature(ctx context.Context, claGroupID, userID string, approved, signed *bool) (*models.Signature, error)
	GetIndividualSignatures(ctx context.Context, claGroupID, userID string, approved, signed *bool) ([]*models.Signature, error)
	GetCorporateSignature(ctx context.Context, claGroupID, companyID string, approved, signed *bool) (*models.Signature, error)
	GetCorporateSignatures(ctx context.Context, claGroupID, companyID string, approved, signed *bool) ([]*models.Signature, error)
	GetCCLASignatures(ctx context.Context, signed, approved *bool) ([]*ItemSignature, error)
	GetSignatureACL(ctx context.Context, signatureID string) ([]string, error)
	GetProjectSignatures(ctx context.Context, params signatures.GetProjectSignaturesParams) (*models.Signatures, error)
	CreateProjectSummaryReport(ctx context.Context, params signatures.CreateProjectSummaryReportParams) (*models.SignatureReport, error)
	GetProjectCompanySignature(ctx context.Context, companyID, projectID string, approved, signed *bool, nextKey *string, pageSize *int64) (*models.Signature, error)
	GetProjectCompanySignatures(ctx context.Context, companyID, projectID string, approved, signed *bool, nextKey *string, sortOrder *string, pageSize *int64) (*models.Signatures, error)
	GetProjectCompanyEmployeeSignatures(ctx context.Context, params signatures.GetProjectCompanyEmployeeSignaturesParams, criteria *ApprovalCriteria) (*models.Signatures, error)
	GetProjectCompanyEmployeeSignature(ctx context.Context, companyModel *models.Company, claGroupModel *models.ClaGroup, employeeUserModel *models.User, wg *sync.WaitGroup, resultChannel chan<- *EmployeeModel, errorChannel chan<- error)
	CreateProjectCompanyEmployeeSignature(ctx context.Context, companyModel *models.Company, claGroupModel *models.ClaGroup, employeeUserModel *models.User) error
	GetCompanySignatures(ctx context.Context, params signatures.GetCompanySignaturesParams, pageSize int64, loadACL bool) (*models.Signatures, error)
	GetCompanyIDsWithSignedCorporateSignatures(ctx context.Context, claGroupID string) ([]SignatureCompanyID, error)
	GetUserSignatures(ctx context.Context, params signatures.GetUserSignaturesParams, pageSize int64, projectID *string) (*models.Signatures, error)
	ProjectSignatures(ctx context.Context, projectID string) (*models.Signatures, error)
	UpdateApprovalList(ctx context.Context, claManager *models.User, claGroupModel *models.ClaGroup, companyID string, params *models.ApprovalList, eventArgs *events.LogEventArgs) (*models.Signature, error)
	AddCLAManager(ctx context.Context, signatureID, claManagerID string) (*models.Signature, error)
	RemoveCLAManager(ctx context.Context, signatureID, claManagerID string) (*models.Signature, error)
	AddSigTypeSignedApprovedID(ctx context.Context, signatureID string, val string) error
	AddUsersDetails(ctx context.Context, signatureID string, userID string) error
	AddSignedOn(ctx context.Context, signatureID string) error
	GetClaGroupICLASignatures(ctx context.Context, claGroupID string, searchTerm *string, approved, signed *bool, pageSize int64, nextKey string, withExtraDetails bool) (*models.IclaSignatures, error)
	GetClaGroupCorporateContributors(ctx context.Context, claGroupID string, companyID *string, pageSize *int64, nextKey *string, searchTerm *string) (*models.CorporateContributorList, error)
	CountClaGroupCorporateContributors(ctx context.Context, claGroupID string, companyID *string, approvedOnly bool, searchTerm *string) (int64, error)
	EclaAutoCreate(ctx context.Context, signatureID string, autoCreateECLA bool) error
	ActivateSignature(ctx context.Context, signatureID string) error
	GetICLAByDate(ctx context.Context, startDate string) ([]ItemSignature, error)
}

type iclaSignatureWithDetails struct {
	IclaSignature        *models.IclaSignature
	SignatureReferenceID string
}

// repository data model
type repository struct {
	stage              string
	dynamoDBClient     *dynamodb.DynamoDB
	companyRepo        company.IRepository
	usersRepo          users.UserRepository
	eventsService      events.Service
	repositoriesRepo   repositories.RepositoryInterface
	ghOrgRepo          github_organizations.RepositoryInterface
	gerritService      gerrits.Service
	signatureTableName string
	approvalRepo       approvals.IRepository
}

// NewRepository creates a new instance of the signature repository service
func NewRepository(awsSession *session.Session, stage string, companyRepo company.IRepository, usersRepo users.UserRepository, eventsService events.Service, repositoriesRepo repositories.RepositoryInterface, ghOrgRepo github_organizations.RepositoryInterface, gerritService gerrits.Service, approvalRepo approvals.IRepository) SignatureRepository {
	return repository{
		stage:              stage,
		dynamoDBClient:     dynamodb.New(awsSession),
		companyRepo:        companyRepo,
		usersRepo:          usersRepo,
		eventsService:      eventsService,
		repositoriesRepo:   repositoriesRepo,
		ghOrgRepo:          ghOrgRepo,
		gerritService:      gerritService,
		signatureTableName: fmt.Sprintf("cla-%s-signatures", stage),
		approvalRepo:       approvalRepo,
	}
}

// ensureSignatureTimestamps ensures that signature has proper timestamps set
func (repo repository) ensureSignatureTimestamps(signature *ItemSignature, isUpdate bool) {
	_, currentTime := utils.CurrentTime()

	// For new signatures, set both created and modified
	if !isUpdate {
		if signature.DateCreated == "" {
			signature.DateCreated = currentTime
		}
	}

	// Always set modified time for both creates and updates
	signature.DateModified = currentTime
}

// CreateIndividualSignature creates a new individual signature
func (repo repository) CreateSignature(ctx context.Context, signature *ItemSignature) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.CreateIndividualSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}

	// Ensure timestamps are set before saving
	repo.ensureSignatureTimestamps(signature, false)

	av, err := dynamodbattribute.MarshalMap(signature)
	if err != nil {
		log.WithFields(f).Warnf("error marshalling signature, error: %v", err)
		return err
	}

	// Add the signature to the database
	_, err = repo.dynamoDBClient.PutItem(&dynamodb.PutItemInput{
		Item:      av,
		TableName: aws.String(repo.signatureTableName),
	})

	if err != nil {
		log.WithFields(f).Warnf("error adding signature to database, error: %v", err)
		return err
	}

	log.WithFields(f).Debugf("successfully added signature to database")

	return nil

}

// GetItemSignature returns the signature for the specified signature id
func (repo repository) GetItemSignature(ctx context.Context, signatureID string) (*ItemSignature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetItemSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}

	// This is the key we want to match
	condition := expression.Key("signature_id").Equal(expression.Value(signatureID))

	// Use the builder to create the expression
	expr, err := expression.NewBuilder().WithKeyCondition(condition).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for signature ID query, signatureID: %s, error: %v", signatureID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		TableName:                 aws.String(repo.signatureTableName),
	}

	// Make the DynamoDB Query API call
	results, queryErr := repo.dynamoDBClient.Query(queryInput)
	if queryErr != nil {
		log.WithFields(f).Warnf("error retrieving signature ID: %s, error: %v", signatureID, queryErr)
		return nil, queryErr
	}

	// No match, didn't find it
	if *results.Count == 0 {
		return nil, nil
	}

	var signature ItemSignature
	err = dynamodbattribute.UnmarshalMap(results.Items[0], &signature)
	if err != nil {
		log.WithFields(f).Warnf("error unmarshalling signature for ID: %s, error: %v", signatureID, err)
		return nil, err
	}

	return &signature, nil
}

// GetItemSignatureConsistent returns the signature for the specified signature id using a strongly
// consistent base-table read, so a decision taken on it reflects every write that already completed
func (repo repository) GetItemSignatureConsistent(ctx context.Context, signatureID string) (*ItemSignature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetItemSignatureConsistent",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}

	result, err := repo.dynamoDBClient.GetItemWithContext(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(repo.signatureTableName),
		Key:            map[string]*dynamodb.AttributeValue{"signature_id": {S: aws.String(signatureID)}},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("error retrieving signature ID: %s", signatureID)
		return nil, err
	}
	if result == nil || len(result.Item) == 0 {
		return nil, nil
	}

	var signature ItemSignature
	if err := dynamodbattribute.UnmarshalMap(result.Item, &signature); err != nil {
		log.WithFields(f).WithError(err).Warnf("error unmarshalling signature for ID: %s", signatureID)
		return nil, err
	}
	return &signature, nil
}

// SaveOrUpdateSignature either creates or updates the signature record
func (repo repository) SaveOrUpdateSignature(ctx context.Context, signature *ItemSignature) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.SaveOrUpdateSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}

	// For SaveOrUpdate, we treat it as an update if DateCreated is already set, otherwise as a create
	isUpdate := signature.DateCreated != ""
	repo.ensureSignatureTimestamps(signature, isUpdate)

	av, err := dynamodbattribute.MarshalMap(signature)

	if err != nil {
		log.WithFields(f).Warnf("error marshalling signature, error: %v", err)
		return err
	}

	input := &dynamodb.PutItemInput{
		Item:      av,
		TableName: aws.String(repo.signatureTableName),
	}

	_, err = repo.dynamoDBClient.PutItem(input)
	if err != nil {
		log.WithFields(f).Warnf("error adding signature to database, error: %v", err)
		return err
	}

	log.WithFields(f).Debugf("successfully added/updated  signature to database")

	return nil
}

// GetCCCLASignatures returns a list of CCLA signatures
func (repo repository) GetCCLASignatures(ctx context.Context, signed, approved *bool) ([]*ItemSignature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetCCLASignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signed":         signed,
		"approved":       approved,
	}

	var filter expression.ConditionBuilder
	pageSize := 1000

	filter = expression.Name("signature_type").Equal(expression.Value("ccla"))
	if signed != nil {
		filter = filter.And(expression.Name("signature_signed").Equal(expression.Value(signed)))
	}
	if approved != nil {
		filter = filter.And(expression.Name("signature_approved").Equal(expression.Value(approved)))
	}

	// Use the expression builder to build the expression
	expr, err := expression.NewBuilder().WithFilter(filter).Build()

	if err != nil {
		log.WithFields(f).Warnf("error building expression for CCLA signatures query, error: %v", err)
		return nil, err
	}

	// Make the DynamoDB Query API call
	input := &dynamodb.ScanInput{
		TableName:                 aws.String(repo.signatureTableName),
		FilterExpression:          expr.Filter(),
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		Limit:                     aws.Int64(int64(pageSize)),
	}

	var signatures []*ItemSignature
	var lastEvaluatedKey map[string]*dynamodb.AttributeValue

	for {
		results, queryErr := repo.dynamoDBClient.Scan(input)
		if queryErr != nil {
			log.WithFields(f).Warnf("error retrieving CCLA signatures, error: %v", queryErr)
			return nil, queryErr
		}

		var items []*ItemSignature
		err = dynamodbattribute.UnmarshalListOfMaps(results.Items, &items)
		if err != nil {
			log.WithFields(f).Warnf("error unmarshalling CCLA signatures from database, error: %v", err)
			return nil, err
		}

		signatures = append(signatures, items...)

		// If the result set is truncated, we'll need to issue another query to fetch the next page
		if results.LastEvaluatedKey == nil {
			break
		}

		lastEvaluatedKey = results.LastEvaluatedKey
		input.ExclusiveStartKey = lastEvaluatedKey
	}

	return signatures, nil

}

// UpdateSignature updates an existing signature
func (repo repository) UpdateSignature(ctx context.Context, signatureID string, updates map[string]interface{}) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.UpdateSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}

	if len(updates) == 0 {
		log.WithFields(f).Warnf("no updates provided")
		return errors.New("no updates provided")
	}

	var updateExpression strings.Builder
	updateExpression.WriteString("SET ")
	attributeValues := make(map[string]*dynamodb.AttributeValue)
	expressionAttributeNames := make(map[string]*string)

	count := 1
	for attr, val := range updates {
		attrPlaceholder := fmt.Sprintf("#A%d", count)
		valPlaceholder := fmt.Sprintf(":v%d", count)

		if count > 1 && count <= len(updates) {
			updateExpression.WriteString(", ")
		}
		updateExpression.WriteString(fmt.Sprintf("%s = %s", attrPlaceholder, valPlaceholder))

		expressionAttributeNames[attrPlaceholder] = aws.String(attr)
		av, err := dynamodbattribute.Marshal(val)
		if err != nil {
			return err
		}
		attributeValues[valPlaceholder] = av

		count++
	}

	log.WithFields(f).Debugf("updating signature using expression: %s", updateExpression.String())
	log.WithFields(f).Debugf("expression attribute names : %+v", expressionAttributeNames)

	input := &dynamodb.UpdateItemInput{
		ExpressionAttributeValues: attributeValues,
		TableName:                 aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		UpdateExpression:         aws.String(updateExpression.String()),
		ExpressionAttributeNames: expressionAttributeNames,
		ReturnValues:             aws.String("UPDATED_NEW"),
	}

	// perform the update
	_, err := repo.dynamoDBClient.UpdateItem(input)
	if err != nil {
		log.WithFields(f).Warnf("error updating signature, error: %v", err)
		return err
	}

	log.WithFields(f).Debugf("successfully updated signature")

	return nil

}

// GetGithubOrganizationsFromApprovalList returns a list of GH organizations stored in the approval list
func (repo repository) GetGithubOrganizationsFromApprovalList(ctx context.Context, signatureID string) ([]models.GithubOrg, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetGithubOrganizationsFromApprovalList",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}
	// get item from dynamoDB table
	result, err := repo.dynamoDBClient.GetItem(&dynamodb.GetItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
	})

	if err != nil {
		log.WithFields(f).Warnf("Error retrieving GH organization approval list for signatureID: %s, error: %v", signatureID, err)
		return nil, err
	}

	itemFromMap, ok := result.Item["github_org_whitelist"]
	if !ok {
		return nil, nil
	}

	var orgs []models.GithubOrg
	for _, org := range itemFromMap.L {
		selected := true
		orgs = append(orgs, models.GithubOrg{
			ID:       org.S,
			Selected: &selected,
		})
	}

	// Sort the array based on the ID
	sort.Slice(orgs, func(i, j int) bool {
		return *orgs[i].ID < *orgs[j].ID
	})

	return orgs, nil
}

// AddGithubOrganizationToApprovalList adds the specified GH organization to the approval list
func (repo repository) AddGithubOrganizationToApprovalList(ctx context.Context, signatureID, GitHubOrganizationID, lfUsername string) ([]models.GithubOrg, error) {
	f := logrus.Fields{
		"functionName":         "v1.signatures.repository.AddGithubOrganizationToApprovalList",
		utils.XREQUESTID:       ctx.Value(utils.XREQUESTID),
		"signatureID":          signatureID,
		"GitHubOrganizationID": GitHubOrganizationID,
	}
	unlock, lockErr := repo.lockGitHubOrgApprovalList(ctx, signatureID)
	if lockErr != nil {
		log.WithFields(f).WithError(lockErr).Warnf("unable to lock the approval lists of signature: %s", signatureID)
		return nil, lockErr
	}
	defer unlock()
	// get item from dynamoDB table
	log.WithFields(f).Debugf("querying database for GitHub organization approval list using signatureID: %s", signatureID)

	result, err := repo.dynamoDBClient.GetItem(&dynamodb.GetItemInput{
		TableName:      aws.String(repo.signatureTableName),
		ConsistentRead: aws.Bool(true),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
	})

	if err != nil {
		log.WithFields(f).Warnf("Error retrieving GitHub organization approval list for signatureID: %s and GH Org: %s, error: %v",
			signatureID, GitHubOrganizationID, err)
		return nil, err
	}
	actor, actorErr := repo.actorACLEntry(result.Item["signature_acl"], lfUsername)
	if actorErr != nil {
		log.WithFields(f).WithError(actorErr).Warn("unable to resolve the acting CLA manager - not updated")
		return nil, actorErr
	}
	if actor == "" {
		return nil, notSignatureManager(f, signatureID)
	}

	itemFromMap, ok := result.Item["github_org_whitelist"]
	if !ok {
		log.WithFields(f).Debugf("signatureID: %s is missing the 'github_org_allowlist' column - will add", signatureID)
		itemFromMap = &dynamodb.AttributeValue{}
	}

	// generate new List L without element to be deleted
	// if we find a org with the same id just return without updating the record
	var newList []*dynamodb.AttributeValue
	for _, element := range itemFromMap.L {
		newList = append(newList, element)
		if *element.S == GitHubOrganizationID {
			log.WithFields(f).Debugf("GitHub organization for signature: %s already in the list - nothing to do, org id: %s",
				signatureID, GitHubOrganizationID)
			return buildResponse(itemFromMap.L), nil
		}
	}

	// Add the organization to list
	log.WithFields(f).Debugf("adding GitHub organization for signature: %s to the list, org id: %s",
		signatureID, GitHubOrganizationID)
	newList = append(newList, &dynamodb.AttributeValue{
		S: aws.String(GitHubOrganizationID),
	})

	// return values flag - Returns all of the attributes of the item, as they appear after the UpdateItem operation.
	addReturnValues := "ALL_NEW" // nolint

	// Update dynamoDB table
	input := &dynamodb.UpdateItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames: map[string]*string{
			"#L": aws.String("github_org_whitelist"),
		},
		ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{
			":l": {
				L: newList,
			},
		},
		UpdateExpression: aws.String("SET #L = :l"),
		ReturnValues:     &addReturnValues,
	}

	managerCondition(input, actor)
	log.WithFields(f).Warnf("updating database record using signatureID: %s with values: %v", signatureID, newList)
	updatedValues, err := repo.dynamoDBClient.UpdateItem(input)
	if err != nil {
		if isConditionalCheckFailed(err) {
			return nil, notSignatureManager(f, signatureID)
		}
		log.WithFields(f).Warnf("Error updating white list, error: %v", err)
		return nil, err
	}

	updatedItemFromMap, ok := updatedValues.Attributes["github_org_whitelist"]
	if !ok {
		msg := fmt.Sprintf("unable to fetch updated github organization approval list values for "+
			"organization id: %s for signature: %s - list is empty - returning empty list",
			GitHubOrganizationID, signatureID)
		log.WithFields(f).Debugf("%s", msg)
		return []models.GithubOrg{}, nil
	}

	return buildResponse(updatedItemFromMap.L), nil
}

// DeleteGithubOrganizationFromApprovalList removes the specified GH organization from the approval list
func (repo repository) DeleteGithubOrganizationFromApprovalList(ctx context.Context, signatureID, GitHubOrganizationID, lfUsername string) ([]models.GithubOrg, error) {
	f := logrus.Fields{
		"functionName":         "v1.signatures.repository.DeleteGithubOrganizationFromApprovalList",
		utils.XREQUESTID:       ctx.Value(utils.XREQUESTID),
		"signatureID":          signatureID,
		"GitHubOrganizationID": GitHubOrganizationID,
	}
	unlock, lockErr := repo.lockGitHubOrgApprovalList(ctx, signatureID)
	if lockErr != nil {
		log.WithFields(f).WithError(lockErr).Warnf("unable to lock the approval lists of signature: %s", signatureID)
		return nil, lockErr
	}
	defer unlock()
	// get item from dynamoDB table
	result, err := repo.dynamoDBClient.GetItem(&dynamodb.GetItemInput{
		TableName:      aws.String(repo.signatureTableName),
		ConsistentRead: aws.Bool(true),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
	})

	if err != nil {
		log.WithFields(f).Warnf("error retrieving GH organization approval list for signatureID: %s and GH Org: %s, error: %v",
			signatureID, GitHubOrganizationID, err)
		return nil, err
	}
	actor, actorErr := repo.actorACLEntry(result.Item["signature_acl"], lfUsername)
	if actorErr != nil {
		log.WithFields(f).WithError(actorErr).Warn("unable to resolve the acting CLA manager - not updated")
		return nil, actorErr
	}
	if actor == "" {
		return nil, notSignatureManager(f, signatureID)
	}

	itemFromMap, ok := result.Item["github_org_whitelist"]
	if !ok {
		log.WithFields(f).Warnf("unable to remove github organization approval list entry: %s for signature: %s - list is empty",
			GitHubOrganizationID, signatureID)
		return nil, errors.New("no github_org_allowlist column")
	}

	// generate new List L without element to be deleted
	var newList []*dynamodb.AttributeValue
	for _, element := range itemFromMap.L {
		if *element.S != GitHubOrganizationID {
			newList = append(newList, element)
		}
	}

	if len(newList) == 0 {
		// Since we don't have any items in our list, we can't simply update dynamoDB with an empty list,
		// Instead:
		// We need to set the value to NULL to clear it out (otherwise we'll get a validation error like:)
		// ValidationException: ExpressionAttributeValues contains invalid value: Supplied AttributeValue
		// is empty, must contain exactly one of the supported data types for the key)

		log.WithFields(f).Debugf("clearing out github org approval list for organization: %s for signature: %s - list is empty",
			GitHubOrganizationID, signatureID)
		nullFlag := true

		// update dynamoDB table
		input := &dynamodb.UpdateItemInput{
			ExpressionAttributeNames: map[string]*string{
				"#L": aws.String("github_org_whitelist"),
			},
			ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{
				":l": {
					NULL: &nullFlag,
				},
			},
			TableName: aws.String(repo.signatureTableName),
			Key: map[string]*dynamodb.AttributeValue{
				"signature_id": {
					S: aws.String(signatureID),
				},
			},
			UpdateExpression: aws.String("SET #L = :l"),
		}

		managerCondition(input, actor)
		_, err = repo.dynamoDBClient.UpdateItem(input)
		if err != nil {
			if isConditionalCheckFailed(err) {
				return nil, notSignatureManager(f, signatureID)
			}
			log.WithFields(f).Warnf("error updating github org approva list to NULL value, error: %v", err)
			return nil, err
		}

		// Return an empty list
		return []models.GithubOrg{}, nil
	}

	// return values flag - Returns all of the attributes of the item, as they appear after the UpdateItem operation.
	updatedReturnValues := "ALL_NEW" // nolint

	// update dynamoDB table
	input := &dynamodb.UpdateItemInput{
		ExpressionAttributeNames: map[string]*string{
			"#L": aws.String("github_org_whitelist"),
		},
		ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{
			":l": {
				L: newList,
			},
		},
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		UpdateExpression: aws.String("SET #L = :l"),
		ReturnValues:     &updatedReturnValues,
	}

	managerCondition(input, actor)
	updatedValues, err := repo.dynamoDBClient.UpdateItem(input)
	if err != nil {
		if isConditionalCheckFailed(err) {
			return nil, notSignatureManager(f, signatureID)
		}
		log.WithFields(f).Warnf("Error updating github org approva list, error: %v", err)
		return nil, err
	}

	updatedItemFromMap, ok := updatedValues.Attributes["github_org_whitelist"]
	if !ok {
		msg := fmt.Sprintf("unable to fetch updated approva list organization values for "+
			"organization id: %s for signature: %s - list is empty - returning empty list",
			GitHubOrganizationID, signatureID)
		log.WithFields(f).Debugf("%s", msg)
		return []models.GithubOrg{}, nil
	}

	return buildResponse(updatedItemFromMap.L), nil

}

// GetSignature returns the signature for the specified signature id
func (repo repository) GetSignature(ctx context.Context, signatureID string) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}
	// This is the key we want to match
	condition := expression.Key("signature_id").Equal(expression.Value(signatureID))

	// Use the builder to create the expression
	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithProjection(buildProjection()).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for signature ID query, signatureID: %s, error: %v",
			signatureID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
	}

	// Make the DynamoDB Query API call
	results, queryErr := repo.dynamoDBClient.Query(queryInput)
	if queryErr != nil {
		log.WithFields(f).Warnf("error retrieving signature ID: %s, error: %v", signatureID, queryErr)
		return nil, queryErr
	}

	// No match, didn't find it
	if *results.Count == 0 {
		return nil, nil
	}

	// Convert the list of DB models to a list of response models - should have zero or 1 given that we query by ID
	signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, "", LoadACLDetails)
	if modelErr != nil {
		log.WithFields(f).Warnf("error converting DB model to response model for signature: %s, error: %v",
			signatureID, modelErr)
		return nil, modelErr
	}

	if len(signatureList) == 0 {
		return nil, nil
	}

	return signatureList[0], nil
}

// CreateOrUpdateSignature either creates or updates the signature record
func (repo repository) UpdateEnvelopeDetails(ctx context.Context, signatureID, envelopeID string, signURL *string) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.UpdateEnvelopeDetails",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
		"envelopeID":     envelopeID,
	}

	log.WithFields(f).Debugf("setting envelope details....")

	updateExpression := "SET signature_envelope_id = :envelopeId "
	expressionAttributeValues := map[string]*dynamodb.AttributeValue{
		":envelopeId": {
			S: aws.String(envelopeID),
		},
	}

	if signURL != nil {
		updateExpression += ",signature_sign_url = :signUrl "
		expressionAttributeValues[":signUrl"] = &dynamodb.AttributeValue{
			S: aws.String(*signURL),
		}
	}

	// Create the update input
	input := &dynamodb.UpdateItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		UpdateExpression:          aws.String(updateExpression),
		ExpressionAttributeValues: expressionAttributeValues,
		ReturnValues:              aws.String("ALL_NEW"),
	}

	// Update the record in the DynamoDB table
	result, err := repo.dynamoDBClient.UpdateItem(input)
	if err != nil {
		log.WithFields(f).Errorf("Error updating signature record: %v", err)
		return nil, err
	}

	// Update the record in the DynamoDB table
	var updatedItem ItemSignature

	if err := dynamodbattribute.UnmarshalMap(result.Attributes, &updatedItem); err != nil {
		log.WithFields(f).Errorf("Error unmarshalling updated item: %v", err)
		return nil, err
	}

	log.WithFields(f).Debugf("updated signature record for: %s", signatureID)
	return &models.Signature{
		SignatureID:          updatedItem.SignatureID,
		SignatureSignURL:     updatedItem.SignatureSignURL,
		ProjectID:            updatedItem.SignatureProjectID,
		SignatureReferenceID: updatedItem.SignatureReferenceID,
	}, nil
}

// GetIndividualSignature returns the signature record for the specified CLA Group and User
func (repo repository) GetIndividualSignature(ctx context.Context, claGroupID, userID string, approved, signed *bool) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":           "v1.signatures.repository.GetIndividualSignature",
		utils.XREQUESTID:         ctx.Value(utils.XREQUESTID),
		"tableName":              repo.signatureTableName,
		"claGroupID":             claGroupID,
		"userID":                 userID,
		"signatureType":          utils.SignatureTypeCLA,
		"signatureReferenceType": utils.SignatureReferenceTypeUser,
		"signatureApproved":      "true",
		"signatureSigned":        "true",
	}

	log.WithFields(f).Debug("querying signature for icla records ...")

	var filterAdded bool
	// These are the keys we want to match for an ICLA Signature with a given CLA Group and User ID
	condition := expression.Key("signature_project_id").Equal(expression.Value(claGroupID)).
		And(expression.Key("signature_reference_id").Equal(expression.Value(userID)))
	var filter expression.ConditionBuilder
	filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)

	if approved != nil {
		filterAdded = true
		searchTermExpression := expression.Name("signature_approved").Equal(expression.Value(aws.BoolValue(approved)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}
	if signed != nil {
		filterAdded = true
		log.WithFields(f).Debugf("adding filter signature_signed: %t", aws.BoolValue(signed))
		searchTermExpression := expression.Name("signature_signed").Equal(expression.Value(aws.BoolValue(signed)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if approved == nil && signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		filterAdded = true
		// log.WithFields(f).Debug("adding filter signature_approved: true and signature_signed: true")
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	builder := expression.NewBuilder().
		WithKeyCondition(condition).
		WithFilter(filter).
		WithProjection(buildProjection())

	// Use the nice builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project ICLA signature query, error: %v", err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		Limit:                     aws.Int64(100),                             // The maximum number of items to evaluate (not necessarily the number of matching items)
		IndexName:                 aws.String(SignatureProjectReferenceIndex), // Name of a secondary index to scan
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		//log.WithFields(f).Debugf("Ran signature project query, results: %+v, error: %+v", results, errQuery)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project ICLA signature ID, error: %v", errQuery)
			return nil, errQuery
		}

		// Convert the list of DB models to a list of response models
		//log.WithFields(f).Debug("Building response models...")
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, claGroupID, LoadACLDetails)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures, error: %v",
				modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		//log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey)
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}
	}

	// Didn't find a matching record
	if len(sigs) == 0 {
		return nil, nil
	}

	if len(sigs) > 1 {
		log.WithFields(f).Warnf("found multiple matching ICLA signatures - found %d total", len(sigs))
	}

	return sigs[0], nil // nolint G602: Potentially accessing slice out of bounds (gosec)
}

// GetIndividualSignature returns the signature record for the specified CLA Group and User
func (repo repository) GetIndividualSignatures(ctx context.Context, claGroupID, userID string, approved, signed *bool) ([]*models.Signature, error) {
	f := logrus.Fields{
		"functionName":           "v1.signatures.repository.GetIndividualSignature",
		utils.XREQUESTID:         ctx.Value(utils.XREQUESTID),
		"tableName":              repo.signatureTableName,
		"claGroupID":             claGroupID,
		"userID":                 userID,
		"signatureType":          utils.SignatureTypeCLA,
		"signatureReferenceType": utils.SignatureReferenceTypeUser,
		"signatureApproved":      "true",
		"signatureSigned":        "true",
	}

	log.WithFields(f).Debug("querying signature for icla records ...")

	var filterAdded bool
	// These are the keys we want to match for an ICLA Signature with a given CLA Group and User ID
	condition := expression.Key("signature_project_id").Equal(expression.Value(claGroupID)).
		And(expression.Key("signature_reference_id").Equal(expression.Value(userID)))
	var filter expression.ConditionBuilder
	filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)

	if approved != nil {
		filterAdded = true
		searchTermExpression := expression.Name("signature_approved").Equal(expression.Value(aws.BoolValue(approved)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}
	if signed != nil {
		filterAdded = true
		log.WithFields(f).Debugf("adding filter signature_signed: %t", aws.BoolValue(signed))
		searchTermExpression := expression.Name("signature_signed").Equal(expression.Value(aws.BoolValue(signed)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if approved == nil && signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		filterAdded = true
		// log.WithFields(f).Debug("adding filter signature_approved: true and signature_signed: true")
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	builder := expression.NewBuilder().
		WithKeyCondition(condition).
		WithFilter(filter).
		WithProjection(buildProjection())

	// Use the nice builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project ICLA signature query, error: %v", err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		Limit:                     aws.Int64(100),                             // The maximum number of items to evaluate (not necessarily the number of matching items)
		IndexName:                 aws.String(SignatureProjectReferenceIndex), // Name of a secondary index to scan
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		//log.WithFields(f).Debugf("Ran signature project query, results: %+v, error: %+v", results, errQuery)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project ICLA signature ID, error: %v", errQuery)
			return nil, errQuery
		}

		// Convert the list of DB models to a list of response models
		//log.WithFields(f).Debug("Building response models...")
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, claGroupID, LoadACLDetails)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures, error: %v",
				modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		//log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey)
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}
	}

	// Didn't find a matching record
	if len(sigs) == 0 {
		return nil, nil
	}

	if len(sigs) > 1 {
		log.WithFields(f).Warnf("found multiple matching ICLA signatures - found %d total", len(sigs))
	}

	return sigs, nil
}

// GetCorporateSignature returns the signature record for the specified CLA Group and Company ID
func (repo repository) GetCorporateSignature(ctx context.Context, claGroupID, companyID string, approved, signed *bool) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":           "v1.signatures.repository.GetCorporateSignature",
		utils.XREQUESTID:         ctx.Value(utils.XREQUESTID),
		"tableName":              repo.signatureTableName,
		"claGroupID":             claGroupID,
		"companyID":              companyID,
		"signatureType":          "ccla",
		"signatureReferenceType": "company",
		"signatureApproved":      utils.BoolValue(approved),
		"signatureSigned":        utils.BoolValue(signed),
	}

	var filterAdded bool
	// These are the keys we want to match for an CCLA Signature with a given CLA Group and Company ID
	condition := expression.Key("signature_project_id").Equal(expression.Value(claGroupID)).
		And(expression.Key("signature_reference_id").Equal(expression.Value(companyID)))
	var filter expression.ConditionBuilder
	filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCCLA)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeCompany)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)

	if approved != nil {
		filterAdded = true
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(aws.BoolValue(approved))), &filterAdded)
	}
	if signed != nil {
		filterAdded = true
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(aws.BoolValue(signed))), &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if approved == nil && signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		filterAdded = true
		//log.WithFields(f).Debug("adding filter signature_approved: true and signature_signed: true")
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	builder := expression.NewBuilder().
		WithKeyCondition(condition).
		WithFilter(filter).
		WithProjection(buildProjection())

	// Use the nice builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project CCLA signature query, error: %v", err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		Limit:                     aws.Int64(100),                             // The maximum number of items to evaluate (not necessarily the number of matching items)
		IndexName:                 aws.String(SignatureProjectReferenceIndex), // Name of a secondary index to scan
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project CCLA signature, error: %v", errQuery)
			return nil, errQuery
		}

		// Convert the list of DB models to a list of response models
		//log.WithFields(f).Debug("Building response models...")
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, claGroupID, LoadACLDetails)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures, error: %v",
				modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		//log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey)
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}
	}

	// Didn't find a matching record
	if len(sigs) == 0 {
		return nil, nil
	}

	if len(sigs) > 1 {
		log.WithFields(f).Warnf("found multiple matching ICLA signatures - found %d total", len(sigs))
	}

	return sigs[0], nil // nolint G602: Potentially accessing slice out of bounds (gosec)
}

// GetCorporateSignatures returns the list signature record for the specified CLA Group and Company ID
func (repo repository) GetCorporateSignatures(ctx context.Context, claGroupID, companyID string, approved, signed *bool) ([]*models.Signature, error) {
	f := logrus.Fields{
		"functionName":           "v1.signatures.repository.GetCorporateSignatures",
		utils.XREQUESTID:         ctx.Value(utils.XREQUESTID),
		"tableName":              repo.signatureTableName,
		"claGroupID":             claGroupID,
		"companyID":              companyID,
		"signatureType":          "ccla",
		"signatureReferenceType": "company",
		"signatureApproved":      utils.BoolValue(approved),
		"signatureSigned":        utils.BoolValue(signed),
	}

	var filterAdded bool
	// These are the keys we want to match for an CCLA Signature with a given CLA Group and Company ID
	condition := expression.Key("signature_project_id").Equal(expression.Value(claGroupID)).
		And(expression.Key("signature_reference_id").Equal(expression.Value(companyID)))
	var filter expression.ConditionBuilder
	filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCCLA)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeCompany)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)

	if approved != nil {
		filterAdded = true
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(aws.BoolValue(approved))), &filterAdded)
	}
	if signed != nil {
		filterAdded = true
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(aws.BoolValue(signed))), &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if approved == nil && signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		filterAdded = true
		//log.WithFields(f).Debug("adding filter signature_approved: true and signature_signed: true")
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	builder := expression.NewBuilder().
		WithKeyCondition(condition).
		WithFilter(filter).
		WithProjection(buildProjection())

	// Use the nice builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project CCLA signature query, error: %v", err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		Limit:                     aws.Int64(100),                             // The maximum number of items to evaluate (not necessarily the number of matching items)
		IndexName:                 aws.String(SignatureProjectReferenceIndex), // Name of a secondary index to scan
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project CCLA signature, error: %v", errQuery)
			return nil, errQuery
		}

		// Convert the list of DB models to a list of response models
		//log.WithFields(f).Debug("Building response models...")
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, claGroupID, LoadACLDetails)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures, error: %v",
				modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		//log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey)
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}
	}

	// Didn't find a matching record
	if len(sigs) == 0 {
		return nil, nil
	}

	if len(sigs) > 1 {
		log.WithFields(f).Warnf("found multiple matching ICLA signatures - found %d total", len(sigs))
	}

	return sigs, nil
}

// GetActivePullRequestMetadata returns the pull request metadata for the given user ID
func (repo repository) GetActivePullRequestMetadata(ctx context.Context, gitHubAuthorUsername, gitHubAuthorEmail string) (*ActivePullRequest, error) {
	f := logrus.Fields{
		"functionName":         "v1.signatures.repository.GetActivePullRequestMetadata",
		utils.XREQUESTID:       ctx.Value(utils.XREQUESTID),
		"gitHubAuthorUsername": gitHubAuthorUsername,
		"gitHubAuthorEmail":    gitHubAuthorEmail,
	}

	if gitHubAuthorUsername == "" && gitHubAuthorEmail == "" {
		return nil, nil
	}

	expr, err := expression.NewBuilder().WithProjection(buildSignatureMetadata()).Build()
	if err != nil {
		log.WithFields(f).WithError(err).Warn("error building expression for user ID query")
		return nil, err
	}

	// Try to lookup based on the following keys - could be indexed by either or both (depends if user shared their
	// email and went through the GitHub authorization flow)
	var keys []string
	if gitHubAuthorUsername != "" {
		keys = append(keys, fmt.Sprintf("active_pr:u:%s", gitHubAuthorUsername))
	}
	if gitHubAuthorEmail != "" {
		keys = append(keys, fmt.Sprintf("active_pr:e:%s", gitHubAuthorEmail))
	}

	var activeSignature ActivePullRequest
	for _, key := range keys {
		itemInput := &dynamodb.GetItemInput{
			Key: map[string]*dynamodb.AttributeValue{
				"key": {S: aws.String(key)},
			},
			ExpressionAttributeNames: expr.Names(),
			ProjectionExpression:     expr.Projection(),
			TableName:                aws.String(fmt.Sprintf("cla-%s-store", repo.stage)),
		}

		// Make the DynamoDb Query API call
		// log.WithFields(f).Debugf("loading active signature using key: %s", key)
		result, queryErr := repo.dynamoDBClient.GetItem(itemInput)
		if queryErr != nil {
			if queryErr.Error() == dynamodb.ErrCodeResourceNotFoundException {
				continue
			}
			log.WithFields(f).WithError(queryErr).Warnf("error retrieving active signature metadata using key: %s", key)
			return nil, queryErr
		}

		if result == nil || result.Item == nil || result.Item["value"] == nil || result.Item["value"].S == nil {
			log.WithFields(f).Debugf("query result is empty for key: %s", key)
			continue
		}
		if result.Item["value"] == nil || result.Item["value"].S == nil {
			log.WithFields(f).Debugf("query result value is empty for key: %s", key)
			continue
		}

		// Clean up the JSON string
		strValue := utils.StringValue(result.Item["value"].S)
		// log.WithFields(f).Debugf("decoding value: %s", strValue)
		if strings.HasSuffix(strValue, "\"") {
			// Trim the leading and trailing quotes from the JSON record
			strValue = strValue[1 : len(strValue)-1]
		}
		// Unescape the JSON string
		strValue = strings.Replace(strValue, "\\\"", "\"", -1)
		// log.WithFields(f).Debugf("decoding value: %s", strValue)

		jsonUnMarshallErr := json.Unmarshal([]byte(strValue), &activeSignature)
		if jsonUnMarshallErr != nil {
			log.WithFields(f).WithError(jsonUnMarshallErr).Warn("unable to convert model for active signature ")
			return nil, jsonUnMarshallErr
		}

		return &activeSignature, nil
	}

	return nil, nil
}

// GetSignatureACL returns the signature ACL for the specified signature id
func (repo repository) GetSignatureACL(ctx context.Context, signatureID string) ([]string, error) {
	acl, _, err := repo.getSignatureACLRecord(ctx, signatureID)
	return acl, err
}

// getSignatureACLRecord returns the stored ACL and whether the signature record exists. A DynamoDB string
// set cannot be empty, so a signature without managers has no signature_acl attribute at all; only the
// found flag tells that apart from a missing record.
func (repo repository) getSignatureACLRecord(ctx context.Context, signatureID string) ([]string, bool, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetSignatureACL",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}
	// Use the nice builder to create the expression
	expr, err := expression.NewBuilder().
		WithProjection(buildSignatureACLProjection()).
		Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for signature ID query, signatureID: %s, error: %v",
			signatureID, err)
		return nil, false, err
	}

	// Assemble the query input parameters
	itemInput := &dynamodb.GetItemInput{
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {S: aws.String(signatureID)},
		},
		ExpressionAttributeNames: expr.Names(),
		ProjectionExpression:     expr.Projection(),
		TableName:                aws.String(repo.signatureTableName),
	}

	// Make the DynamoDB Query API call
	result, queryErr := repo.dynamoDBClient.GetItem(itemInput)
	if queryErr != nil {
		log.WithFields(f).Warnf("error retrieving signature ID: %s, error: %v", signatureID, queryErr)
		return nil, false, queryErr
	}

	// No match, didn't find it
	if len(result.Item) == 0 {
		return nil, false, nil
	}

	var dbModel DBManagersModel
	// Unmarshall the DB response
	unmarshallErr := dynamodbattribute.UnmarshalMap(result.Item, &dbModel)
	if unmarshallErr != nil {
		log.WithFields(f).Warnf("error converting DB model signature query using signature ID: %s, error: %v",
			signatureID, unmarshallErr)
		return nil, false, unmarshallErr
	}

	return dbModel.SignatureACL, true, nil
}

// Adds the specified expression to the current filter using the And operator. This routine checks the filter added flag
// to determine if a previous filter was set.  After this function executes, the filterAdded value will be set to true.
func addAndCondition(filter expression.ConditionBuilder, cond expression.ConditionBuilder, filterAdded *bool) expression.ConditionBuilder {
	if *filterAdded {
		return filter.And(cond)
	}
	*filterAdded = true
	return cond
}

// GetProjectSignatures returns a list of signatures for the specified project
func (repo repository) GetProjectSignatures(ctx context.Context, params signatures.GetProjectSignaturesParams) (*models.Signatures, error) { // nolint
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetProjectSignatures",
		"tableName":      repo.signatureTableName,
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"claGroupID":     params.ProjectID,
		"signatureType":  aws.StringValue(params.SignatureType),
		"searchField":    aws.StringValue(params.SearchField),
		"searchTerm":     aws.StringValue(params.SearchTerm),
		"fullMatch":      aws.BoolValue(params.FullMatch),
		"pageSize":       aws.Int64Value(params.PageSize),
		"nextKey":        aws.StringValue(params.NextKey),
		"sortOrder":      aws.StringValue(params.SortOrder),
	}

	// Always sort by date
	indexName := SignatureProjectDateIDIndex

	realPageSize := int64(1000)
	if params.PageSize != nil && *params.PageSize > 0 {
		realPageSize = *params.PageSize
	}

	// This is the key we want to match
	condition := expression.Key("signature_project_id").Equal(expression.Value(params.ProjectID))
	builder := expression.NewBuilder().WithKeyCondition(condition).WithProjection(buildProjection())

	var filter expression.ConditionBuilder
	var filterAdded = false

	if params.ClaType != nil || params.SignatureType != nil {
		switch getCLATypeFromParams(params) {
		case utils.ClaTypeICLA:
			log.WithFields(f).Debugf("adding ICLA filters: signature_type: %s, signature_reference_type: %s, signature_user_ccla_company_id: not exists", utils.SignatureTypeCLA, utils.SignatureReferenceTypeUser)
			filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)
		case utils.ClaTypeECLA:
			log.WithFields(f).Debugf("adding ECLA filters: signature_type: %s, signature_reference_type: %s, signature_user_ccla_company_id: exists", utils.SignatureTypeCLA, utils.SignatureReferenceTypeUser)
			filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeExists(), &filterAdded)
		case utils.ClaTypeCCLA:
			log.WithFields(f).Debugf("adding CCLA filters: signature_type: %s, signature_reference_type: %s, signature_user_ccla_company_id: not exists", utils.SignatureTypeCCLA, utils.SignatureReferenceTypeCompany)
			filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCCLA)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeCompany)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)
		}
	}

	if params.SearchTerm != nil && utils.StringValue(params.SearchTerm) != "" {
		//if *params.FullMatch {
		//	indexName = SignatureReferenceSearchIndex
		//	log.WithFields(f).Debugf("adding filter signature_reference_name_lower: %s", strings.ToLower(utils.StringValue(params.SearchTerm)))
		//	condition = condition.And(expression.Key("signature_reference_name_lower").Equal(expression.Value(strings.ToLower(utils.StringValue(params.SearchTerm)))))
		//} // else {
		log.WithFields(f).Debugf("adding filters signature_reference_name_lower: %s or user_email: %s", strings.ToLower(utils.StringValue(params.SearchTerm)), strings.ToLower(utils.StringValue(params.SearchTerm)))
		searchTermExpression := expression.Name("signature_reference_name_lower").Contains(strings.ToLower(utils.StringValue(params.SearchTerm))).
			Or(expression.Name("user_email").Contains(strings.ToLower(utils.StringValue(params.SearchTerm))))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
		//}
	}

	if params.Approved != nil {
		log.WithFields(f).Debugf("adding signature_approved: %t filter", aws.BoolValue(params.Approved))
		searchTermExpression := expression.Name("signature_approved").Equal(expression.Value(params.Approved))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	if params.Signed != nil {
		log.WithFields(f).Debugf("adding signature_signed: %t filter", aws.BoolValue(params.Signed))
		searchTermExpression := expression.Name("signature_signed").Equal(expression.Value(params.Signed))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if params.Approved == nil && params.Signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		log.WithFields(f).Debug("adding signature_approved: true and signature_signed: true filters")
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	if filterAdded {
		builder = builder.WithFilter(filter)
	}

	// Use the builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("error building expression for project signature query, projectID: %s, error: %v", params.ProjectID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		Limit:                     aws.Int64(realPageSize), // The maximum number of items to evaluate (not necessarily the number of matching items)
		IndexName:                 aws.String(indexName),   // Name of a secondary index to scan
	}
	f["indexName"] = indexName
	log.WithFields(f).Debugf("queryInput: %+v", queryInput)

	if params.NextKey != nil {
		queryInput.ExclusiveStartKey, err = decodeNextKey(*params.NextKey)
		if err != nil {
			log.WithFields(f).WithError(err).Warn("problem decoding next key value")
			return nil, err
		}
		log.WithFields(f).Debugf("received a nextKey, value: %s - decoded: %+v", *params.NextKey, queryInput.ExclusiveStartKey)
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project signature ID for project: %s, error: %v",
				params.ProjectID, errQuery)
			return nil, errQuery
		}
		log.WithFields(f).Debugf("returned %d results", len(results.Items))

		// Convert the list of DB models to a list of response models
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, params.ProjectID, LoadACLDetails)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures with project %s, error: %v",
				params.ProjectID, modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}

		if int64(len(sigs)) >= realPageSize {
			break
		}
	}

	// How many total records do we have - may not be up-to-date as this value is updated only periodically
	describeTableInput := &dynamodb.DescribeTableInput{
		TableName: &repo.signatureTableName,
	}
	describeTableResult, err := repo.dynamoDBClient.DescribeTable(describeTableInput)
	if err != nil {
		log.WithFields(f).Warnf("error retrieving total record count for project: %s, error: %v", params.ProjectID, err)
		return nil, err
	}

	// Meta-data for the response
	totalCount := *describeTableResult.Table.ItemCount
	if int64(len(sigs)) > realPageSize {
		sigs = sigs[0:realPageSize]
		lastEvaluatedKey = sigs[realPageSize-1].SignatureID
	}

	if len(lastEvaluatedKey) > 0 {
		log.WithFields(f).Debug("building next key...")
		encodedString, err := buildNextKey(indexName, sigs[len(sigs)-1])
		if err != nil {
			log.WithFields(f).WithError(err).Warn("unable to build nextKey")
		}
		lastEvaluatedKey = encodedString
		log.WithFields(f).Debugf("lastEvaluatedKey encoded is: %s", encodedString)
	}

	log.WithFields(f).Debugf("returning %d signatures for CLA Group ID: %s", len(sigs), params.ProjectID)
	return &models.Signatures{
		ProjectID:      params.ProjectID,
		ResultCount:    int64(len(sigs)),
		TotalCount:     totalCount,
		LastKeyScanned: lastEvaluatedKey,
		Signatures:     sigs,
	}, nil
}

// getCLATypeFromParams helper function to combine the new CLA Type parameter and the old legacy signature type parameter - returns one of the values from utils.ClaTypeICLA, utils.ClaTypeECLA, utils.ClaTypeCCLA or empty string if nothing matches
func getCLATypeFromParams(params signatures.GetProjectSignaturesParams) string {
	if params.ClaType != nil {
		return strings.ToLower(*params.ClaType)
	} else if params.SignatureType != nil {
		// ICLA -> CLAType == icla, SignatureType == cla
		// ECLA -> CLAType == ecla, SignatureType == ecla
		// CCLA -> CLAType == ccla, SignatureType == ccla
		if strings.ToLower(*params.SignatureType) == "cla" {
			return utils.ClaTypeICLA
		}

		return strings.ToLower(*params.SignatureType)
	}

	return ""
}

// CreateProjectSummaryReport generates a project summary report based on the specified input
func (repo repository) CreateProjectSummaryReport(ctx context.Context, params signatures.CreateProjectSummaryReportParams) (*models.SignatureReport, error) { // nolint
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.CreateProjectSummaryReport",
		"tableName":      repo.signatureTableName,
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"claGroupID":     params.ProjectID,
		"signatureType":  aws.StringValue(params.SignatureType),
		"searchField":    aws.StringValue(params.SearchField),
		"searchTerm":     aws.StringValue(params.SearchTerm),
		"fullMatch":      aws.BoolValue(params.FullMatch),
		"pageSize":       aws.Int64Value(params.PageSize),
		"nextKey":        aws.StringValue(params.NextKey),
		"sortOrder":      aws.StringValue(params.SortOrder),
		"approved":       utils.BoolValue(params.Approved),
		"signed":         utils.BoolValue(params.Signed),
		"companyIDList":  params.Body,
	}

	indexName := SignatureProjectIDIndex
	if params.SortOrder != nil && *params.SortOrder != "" {
		indexName = SignatureProjectDateIDIndex
	}

	realPageSize := int64(100)
	if params.PageSize != nil && *params.PageSize > 0 {
		realPageSize = *params.PageSize
	}

	// This is the key we want to match
	condition := expression.Key("signature_project_id").Equal(expression.Value(params.ProjectID))

	builder := expression.NewBuilder().WithProjection(buildProjection())
	var filter expression.ConditionBuilder
	var filterAdded bool

	if params.ClaType != nil {
		filterAdded = true
		if strings.ToLower(*params.ClaType) == utils.ClaTypeICLA {
			log.WithFields(f).Debugf("adding ICLA filters: signature_type: %s, signature_reference_type: %s, signature_user_ccla_company_id: not exists", utils.SignatureTypeCLA, utils.SignatureReferenceTypeUser)
			filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)
		} else if strings.ToLower(*params.ClaType) == utils.ClaTypeECLA {
			log.WithFields(f).Debugf("adding ECLA filters: signature_type: %s, signature_reference_type: %s, signature_user_ccla_company_id: exists", utils.SignatureTypeCLA, utils.SignatureReferenceTypeUser)
			filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeExists(), &filterAdded)
		} else if strings.ToLower(*params.ClaType) == utils.ClaTypeCCLA {
			log.WithFields(f).Debugf("adding CCLA filters: signature_type: %s, signature_reference_type: %s, signature_user_ccla_company_id: not exists", utils.SignatureTypeCCLA, utils.SignatureReferenceTypeCompany)
			filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCCLA)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeCompany)), &filterAdded)
			filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)
		}
	} else {
		if params.SearchField != nil {
			searchFieldExpression := expression.Name("signature_reference_type").Equal(expression.Value(params.SearchField))
			filter = addAndCondition(filter, searchFieldExpression, &filterAdded)
		}

		if params.SignatureType != nil {
			if params.SearchTerm != nil && (params.FullMatch != nil && !*params.FullMatch) {
				indexName = SignatureProjectIDTypeIndex
				condition = condition.And(expression.Key("signature_type").Equal(expression.Value(strings.ToLower(*params.SignatureType))))
			} else {
				signatureTypeExpression := expression.Name("signature_type").Equal(expression.Value(params.SignatureType))
				filter = addAndCondition(filter, signatureTypeExpression, &filterAdded)
			}
			if *params.SignatureType == utils.ClaTypeCCLA {
				signatureReferenceIDExpression := expression.Name("signature_reference_id").AttributeExists()
				signatureUserCclaCompanyIDExpression := expression.Name("signature_user_ccla_company_id").AttributeNotExists()
				filter = addAndCondition(filter, signatureReferenceIDExpression, &filterAdded)
				filter = addAndCondition(filter, signatureUserCclaCompanyIDExpression, &filterAdded)
			}
		}

		if params.SearchTerm != nil && utils.StringValue(params.SearchTerm) != "" {
			if utils.BoolValue(params.FullMatch) {
				indexName = SignatureReferenceSearchIndex
				condition = condition.And(expression.Key("signature_reference_name_lower").Equal(expression.Value(strings.ToLower(utils.StringValue(params.SearchTerm)))))
			} else {
				searchTermExpression := expression.Name("signature_reference_name_lower").Contains(strings.ToLower(utils.StringValue(params.SearchTerm))).
					Or(expression.Name("user_email").Contains(strings.ToLower(utils.StringValue(params.SearchTerm))))
				filter = addAndCondition(filter, searchTermExpression, &filterAdded)
			}
		}
	}

	if params.Approved != nil {
		filterAdded = true
		//log.WithFields(f).Debugf("adding filter signature_approved: %t", aws.BoolValue(params.Approved))
		searchTermExpression := expression.Name("signature_approved").Equal(expression.Value(aws.BoolValue(params.Approved)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}
	if params.Signed != nil {
		filterAdded = true
		//log.WithFields(f).Debugf("adding filter signature_signed: %t", aws.BoolValue(params.Signed))
		searchTermExpression := expression.Name("signature_signed").Equal(expression.Value(aws.BoolValue(params.Signed)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if params.Approved == nil && params.Signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		filterAdded = true
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	if len(params.Body) > 0 {
		// expression.Name("Color").In(expression.Value("red"), expression.Value("green"), expression.Value("blue"))
		var referenceIDExpressions []expression.OperandBuilder
		for _, value := range params.Body {
			referenceIDExpressions = append(referenceIDExpressions, expression.Value(value))
		}
		if len(referenceIDExpressions) == 1 {
			filter = addAndCondition(filter, expression.Name("signature_reference_id").In(referenceIDExpressions[0]), &filterAdded)
		} else if len(referenceIDExpressions) > 1 {
			filter = addAndCondition(filter, expression.Name("signature_reference_id").In(referenceIDExpressions[0], referenceIDExpressions[1:]...), &filterAdded)
		}
	}

	if filterAdded {
		builder = builder.WithFilter(filter)
	}
	builder = builder.WithKeyCondition(condition)

	// Use the nice builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project signature query, projectID: %s, error: %v",
			params.ProjectID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		Limit:                     aws.Int64(realPageSize), // The maximum number of items to evaluate (not necessarily the number of matching items)
		IndexName:                 aws.String(indexName),   // Name of a secondary index to scan
	}
	f["indexName"] = indexName

	// If we have the next key, set the exclusive start key value
	if params.NextKey != nil {
		log.WithFields(f).Debugf("received a nextKey, value: %s", *params.NextKey)
		// The primary key of the first item that this operation will evaluate.
		// and the query key (if not the same)
		queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: params.NextKey,
			},
			"signature_project_id": {
				S: &params.ProjectID,
			},
		}
		if params.FullMatch != nil && *params.FullMatch && params.SearchTerm != nil && utils.StringValue(params.SearchTerm) != "" {
			queryInput.ExclusiveStartKey["signature_reference_name_lower"] = &dynamodb.AttributeValue{
				S: params.SearchTerm,
			}
		}
	}

	sigs := make([]*models.SignatureSummary, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project signature ID for project: %s, error: %v",
				params.ProjectID, errQuery)
			return nil, errQuery
		}

		// Convert the list of DB models to a list of response models
		signatureList, modelErr := repo.buildProjectSignatureSummaryModels(ctx, results, params.ProjectID)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures with project %s, error: %v",
				params.ProjectID, modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		//log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey)
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}

		if int64(len(sigs)) >= realPageSize {
			break
		}
	}

	// How many total records do we have - may not be up-to-date as this value is updated only periodically
	describeTableInput := &dynamodb.DescribeTableInput{
		TableName: &repo.signatureTableName,
	}
	describeTableResult, err := repo.dynamoDBClient.DescribeTable(describeTableInput)
	if err != nil {
		log.WithFields(f).Warnf("error retrieving total record count for project: %s, error: %v", params.ProjectID, err)
		return nil, err
	}

	// Meta-data for the response
	totalCount := *describeTableResult.Table.ItemCount
	if int64(len(sigs)) > realPageSize {
		sigs = sigs[0:realPageSize]
		lastEvaluatedKey = sigs[realPageSize-1].SignatureID
	}

	return &models.SignatureReport{
		ProjectID:      params.ProjectID,
		ResultCount:    int64(len(sigs)),
		TotalCount:     totalCount,
		LastKeyScanned: lastEvaluatedKey,
		Signatures:     sigs,
	}, nil
}

// GetProjectCompanySignature returns the signature for the specified project and specified company with the other query flags
func (repo repository) GetProjectCompanySignature(ctx context.Context, companyID, projectID string, approved, signed *bool, nextKey *string, pageSize *int64) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetProjectCompanySignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"companyID":      companyID,
		"projectID":      projectID,
		"approved":       aws.BoolValue(approved),
		"signed":         aws.BoolValue(signed),
		"pageSize":       aws.Int64Value(pageSize),
		"nextKey":        aws.StringValue(nextKey),
	}

	log.WithFields(f).Debug("querying for project company signature...")
	sortOrder := utils.SortOrderAscending
	sigs, getErr := repo.GetProjectCompanySignatures(ctx, companyID, projectID, signed, approved, nextKey, &sortOrder, pageSize)
	if getErr != nil {
		log.WithFields(f).WithError(getErr).Warn("problem loading project company signatures...")
		return nil, getErr
	}

	if sigs == nil || len(sigs.Signatures) == 0 {
		return nil, nil
	}

	if len(sigs.Signatures) > 1 {
		log.WithFields(f).Warnf("more than 1 project company signatures returned in result using company ID: %s, project ID: %s - will return fist record",
			companyID, projectID)
	}

	log.WithFields(f).Debugf("returning project company signature")
	return sigs.Signatures[0], nil
}

// GetProjectCompanySignatures returns a list of signatures for the specified project and specified company
func (repo repository) GetProjectCompanySignatures(ctx context.Context, companyID, projectID string, approved, signed *bool, nextKey *string, sortOrder *string, pageSize *int64) (*models.Signatures, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetProjectCompanySignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"companyID":      companyID,
		"projectID":      projectID,
		"nextKey":        aws.StringValue(nextKey),
		"sortOrder":      aws.StringValue(sortOrder),
		"pageSize":       aws.Int64Value(pageSize),
		"approved":       utils.BoolValue(approved),
		"signed":         utils.BoolValue(signed),
	}

	var filterAdded bool
	// These are the keys we want to match
	//condition := expression.Key("signature_project_id").Equal(expression.Value(projectID))
	condition := expression.Key("signature_project_id").Equal(expression.Value(projectID)).
		And(expression.Key("signature_reference_id").Equal(expression.Value(companyID)))
	var filter expression.ConditionBuilder
	filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCCLA)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeCompany)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)

	if approved != nil {
		filterAdded = true
		//log.WithFields(f).Debugf("adding filter signature_approved: %t", aws.BoolValue(approved))
		searchTermExpression := expression.Name("signature_approved").Equal(expression.Value(aws.BoolValue(approved)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}
	if signed != nil {
		filterAdded = true
		//log.WithFields(f).Debugf("adding filter signature_signed: %t", aws.BoolValue(signed))
		searchTermExpression := expression.Name("signature_signed").Equal(expression.Value(aws.BoolValue(signed)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if approved == nil && signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		filterAdded = true
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	limit := int64(10)
	if pageSize != nil {
		limit = *pageSize
	}
	log.WithFields(f).Debugf("page size %d", limit)

	// Use the nice builder to create the expression
	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithFilter(filter).WithProjection(buildProjection()).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project signature ID query, project: %s, error: %v",
			projectID, err)
		return nil, err
	}

	indexName := SignatureProjectReferenceIndex
	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		FilterExpression:          expr.Filter(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(indexName), // Name of a secondary index to scan
		Limit:                     aws.Int64(limit),
	}

	// If we have the next key, set the exclusive start key value
	if nextKey != nil {
		queryInput.ExclusiveStartKey, err = decodeNextKey(*nextKey)
		if err != nil {
			log.WithFields(f).WithError(err).Warn("problem decoding next key value")
			return nil, err
		}
		//log.WithFields(f).Debugf("received a nextKey, value: %s - decoded: %+v", *nextKey, queryInput.ExclusiveStartKey)
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		// log.WithFields(f).Debugf("executing query for input: %+v", queryInput)
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).WithError(errQuery).Warnf("error retrieving project signature ID for project: %s with company: %s, error: %v",
				projectID, companyID, errQuery)
			return nil, errQuery
		}
		log.WithFields(f).Debugf("query response received with %d results", len(results.Items))

		// If we have any results - may not have any after filters are applied, but may have more records to page through...
		if len(results.Items) > 0 {
			// Convert the list of DB models to a list of response models
			//log.WithFields(f).Debugf("building response model for %d results", len(results.Items))
			signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, projectID, LoadACLDetails)
			if modelErr != nil {
				log.WithFields(f).Warnf("error converting DB model to response model for signatures with project %s with company: %s, error: %v",
					projectID, companyID, modelErr)
				return nil, modelErr
			}

			// Add to the signatures response model to the list
			sigs = append(sigs, signatureList...)
		}

		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
				"signature_id": {
					S: aws.String(lastEvaluatedKey),
				},
				"signature_project_id": {
					S: aws.String(projectID),
				},
				"signature_reference_id": {
					S: aws.String(companyID),
				},
			}
		} else {
			lastEvaluatedKey = ""
		}

		if int64(len(sigs)) >= limit {
			break
		}
	}

	// How many total records do we have - may not be up-to-date as this value is updated only periodically
	describeTableInput := &dynamodb.DescribeTableInput{
		TableName: &repo.signatureTableName,
	}
	describeTableResult, err := repo.dynamoDBClient.DescribeTable(describeTableInput)
	if err != nil {
		log.WithFields(f).Warnf("error retrieving total record count for project: %s, error: %v", projectID, err)
		return nil, err
	}

	// Calculate the next key - this uses a compound key - need to encode it before sharing with the caller
	if len(lastEvaluatedKey) > 0 {
		log.WithFields(f).Debug("building next key...")
		encodedString, err := buildNextKey(indexName, sigs[len(sigs)-1])
		if err != nil {
			log.WithFields(f).WithError(err).Warn("unable to build nextKey")
		}
		lastEvaluatedKey = encodedString
		//log.WithFields(f).Debugf("lastEvaluatedKey encoded is: %s", encodedString)
	}

	// Meta-data for the response
	totalCount := *describeTableResult.Table.ItemCount

	return &models.Signatures{
		ProjectID:      projectID,
		ResultCount:    int64(len(sigs)),
		TotalCount:     totalCount,
		LastKeyScanned: lastEvaluatedKey,
		Signatures:     sigs,
	}, nil
}

// ProjectSignatures - get project signatures with no pagination
func (repo repository) ProjectSignatures(ctx context.Context, projectID string) (*models.Signatures, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.ProjectSignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"projectID":      projectID,
	}

	indexName := SignatureProjectIDIndex

	// This is the key we want to match
	condition := expression.Key("signature_project_id").Equal(expression.Value(projectID))

	builder := expression.NewBuilder().WithProjection(buildProjection())
	var filter expression.ConditionBuilder
	var filterAdded bool

	// Filter condition to cater for approved and signed signatures
	signatureApprovedExpression := expression.Name("signature_approved").Equal(expression.Value(true))
	filter = addAndCondition(filter, signatureApprovedExpression, &filterAdded)

	signatureSignedExpression := expression.Name("signature_signed").Equal(expression.Value(true))
	filter = addAndCondition(filter, signatureSignedExpression, &filterAdded)

	if filterAdded {
		builder = builder.WithFilter(filter)
	}
	builder = builder.WithKeyCondition(condition)

	// Use the nice builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project signature query, projectID: %s, error: %v",
			projectID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(indexName), // Name of a secondary index to scan
	}

	results, errQuery := repo.dynamoDBClient.Query(queryInput)

	if errQuery != nil {
		log.WithFields(f).Warnf("error retrieving project signature ID for project: %s, error: %v",
			projectID, errQuery)
		return nil, errQuery
	}

	// Convert the list of DB models to a list of response models
	sigs, modelErr := repo.buildProjectSignatureModels(ctx, results, projectID, LoadACLDetails)
	if modelErr != nil {
		log.WithFields(f).Warnf("error converting DB model to response model for signatures with project %s, error: %v",
			projectID, modelErr)
		return nil, modelErr
	}

	return &models.Signatures{
		ProjectID:  projectID,
		Signatures: sigs,
	}, nil
}

// InvalidationMetadata carries the invalidation attribution stored on the signature record
type InvalidationMetadata struct {
	InvalidatedBy string
	Reason        string
	Note          string
}

// InvalidateProjectRecord invalidates the specified project record by setting the signature_approved flag to false
func (repo repository) InvalidateProjectRecord(ctx context.Context, signatureID, note string) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.InvalidateProjectRecord",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}

	// Update project signatures for signature_approved and notes attributes
	signatureTableName := fmt.Sprintf("cla-%s-signatures", repo.stage)

	expressionAttributeNames := map[string]*string{}
	expressionAttributeValues := map[string]*dynamodb.AttributeValue{}
	updateExpression := "SET " // nolint

	expressionAttributeNames["#A"] = aws.String("signature_approved")
	expressionAttributeValues[":a"] = &dynamodb.AttributeValue{BOOL: aws.Bool(false)}
	updateExpression = updateExpression + " #A = :a,"

	expressionAttributeNames["#S"] = aws.String("note")
	expressionAttributeValues[":s"] = &dynamodb.AttributeValue{S: aws.String(note)}
	updateExpression = updateExpression + " #S = :s"

	input := &dynamodb.UpdateItemInput{
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames:  expressionAttributeNames,
		ExpressionAttributeValues: expressionAttributeValues,
		UpdateExpression:          &updateExpression,
		TableName:                 aws.String(signatureTableName),
	}

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("error updating signature_approved for signature_id : %s error : %v ", signatureID, updateErr)
		return updateErr
	}

	return nil
}

// InvalidateProjectRecordWithMetadata invalidates the specified project record by setting the
// signature_approved flag to false and records the invalidation attribution. The attribution
// attributes (date_invalidated, invalidated_by, invalidation_reason, invalidation_note) are
// first-write-wins so a re-invalidation never destroys the record of a prior invalidation;
// attributes missing on pre-feature records are still populated.
func (repo repository) InvalidateProjectRecordWithMetadata(ctx context.Context, signatureID, note string, metadata *InvalidationMetadata) error {
	return repo.invalidateProjectRecord(ctx, "v1.signatures.repository.InvalidateProjectRecordWithMetadata", signatureID, note, metadata, nil, false)
}

// invalidateApprovedProjectRecord is the approval list removal write: it lands only while the record
// is still approved, so an already invalidated acknowledgment - even one invalidated after the removal
// read it - stays untouched (#2897) and the removal is reported as not applied
func (repo repository) invalidateApprovedProjectRecord(ctx context.Context, signatureID, note string, metadata *InvalidationMetadata) (bool, error) {
	err := repo.invalidateProjectRecord(ctx, "v1.signatures.repository.invalidateApprovedProjectRecord", signatureID, note, metadata, nil, true)
	if errors.Is(err, ErrSignatureModifiedConcurrently) {
		return false, nil
	}
	return err == nil, err
}

// ReinvalidateProjectRecordWithMetadata deliberately invalidates a removal-voided record, replacing its
// attribution; the write is pinned to the snapshot the decision was made on and reports
// ErrSignatureModifiedConcurrently when the record changed meanwhile
func (repo repository) ReinvalidateProjectRecordWithMetadata(ctx context.Context, existing *ItemSignature, note string, metadata *InvalidationMetadata) error {
	return repo.invalidateProjectRecord(ctx, "v1.signatures.repository.ReinvalidateProjectRecordWithMetadata", existing.SignatureID, note, metadata, existing, false)
}

func (repo repository) invalidateProjectRecord(ctx context.Context, functionName, signatureID, note string, metadata *InvalidationMetadata, pinned *ItemSignature, approvedOnly bool) error {
	f := logrus.Fields{
		"functionName":   functionName,
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}

	signatureTableName := fmt.Sprintf("cla-%s-signatures", repo.stage)

	_, now := utils.CurrentTime()

	expressionAttributeNames, expressionAttributeValues, updateExpression := invalidationUpdateExpression(note, now, metadata, pinned != nil)

	input := &dynamodb.UpdateItemInput{
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames:  expressionAttributeNames,
		ExpressionAttributeValues: expressionAttributeValues,
		UpdateExpression:          &updateExpression,
		TableName:                 aws.String(signatureTableName),
	}
	if pinned != nil {
		input.ConditionExpression = aws.String(reinvalidationCondition(pinned, expressionAttributeNames, expressionAttributeValues))
	} else if approvedOnly {
		expressionAttributeNames["#ID"] = aws.String("signature_id")
		expressionAttributeValues[":ca"] = &dynamodb.AttributeValue{BOOL: aws.Bool(true)}
		input.ConditionExpression = aws.String("attribute_exists(#ID) AND #A = :ca")
	}

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		if aerr, ok := updateErr.(awserr.Error); ok && aerr.Code() == dynamodb.ErrCodeConditionalCheckFailedException {
			if approvedOnly {
				log.WithFields(f).Debugf("signature %s is not approved - leaving it untouched", signatureID)
			} else {
				log.WithFields(f).Warnf("signature %s changed concurrently - invalidation not applied", signatureID)
			}
			return ErrSignatureModifiedConcurrently
		}
		log.WithFields(f).Warnf("error updating signature_approved for signature_id : %s error : %v ", signatureID, updateErr)
		return updateErr
	}

	return nil
}

// reinvalidationCondition pins the overwrite to the removal-voided snapshot it was decided on: the record
// still exists, is still unapproved and carries the same note and attribution (a pinned attribute may
// only be missing when it was read as its zero value)
func reinvalidationCondition(existing *ItemSignature, names map[string]*string, values map[string]*dynamodb.AttributeValue) string {
	names["#ID"] = aws.String("signature_id")
	values[":ca"] = &dynamodb.AttributeValue{BOOL: aws.Bool(false)}
	condition := "attribute_exists(#ID) AND (attribute_not_exists(#A) OR #A = :ca)"
	for _, pinned := range []struct{ name, placeholder, attribute, read string }{
		{"#S", ":cs", "note", existing.Note},
		{"#DI", ":cdi", "date_invalidated", existing.DateInvalidated},
		{"#IB", ":cib", "invalidated_by", existing.InvalidatedBy},
		{"#IR", ":cir", "invalidation_reason", existing.InvalidationReason},
		{"#IN", ":cin", "invalidation_note", existing.InvalidationNote},
	} {
		names[pinned.name] = aws.String(pinned.attribute)
		values[pinned.placeholder] = &dynamodb.AttributeValue{S: aws.String(pinned.read)}
		if pinned.read == "" {
			condition += " AND (attribute_not_exists(" + pinned.name + ") OR " + pinned.name + " = " + pinned.placeholder + ")"
		} else {
			condition += " AND " + pinned.name + " = " + pinned.placeholder
		}
	}
	return condition
}

// invalidationUpdateExpression assembles the invalidation update: approval revoked, note replaced,
// every attribution attribute first-write-wins via if_not_exists, date_modified refreshed;
// overwrite mode sets the attribution plainly and removes what is not supplied.
func invalidationUpdateExpression(note, now string, metadata *InvalidationMetadata, overwrite bool) (map[string]*string, map[string]*dynamodb.AttributeValue, string) {
	expressionAttributeNames := map[string]*string{}
	expressionAttributeValues := map[string]*dynamodb.AttributeValue{}
	updateExpression := "SET " // nolint

	expressionAttributeNames["#A"] = aws.String("signature_approved")
	expressionAttributeValues[":a"] = &dynamodb.AttributeValue{BOOL: aws.Bool(false)}
	updateExpression = updateExpression + " #A = :a,"

	expressionAttributeNames["#S"] = aws.String("note")
	expressionAttributeValues[":s"] = &dynamodb.AttributeValue{S: aws.String(note)}
	updateExpression = updateExpression + " #S = :s,"

	assign := func(name, value string) string {
		if overwrite {
			return fmt.Sprintf(" %s = %s,", name, value)
		}
		return fmt.Sprintf(" %s = if_not_exists(%s, %s),", name, name, value)
	}

	expressionAttributeNames["#DI"] = aws.String("date_invalidated")
	expressionAttributeValues[":di"] = &dynamodb.AttributeValue{S: aws.String(now)}
	updateExpression = updateExpression + assign("#DI", ":di")

	var stale []string
	attribution := func(name, value, attribute, content string) {
		if content != "" {
			expressionAttributeNames[name] = aws.String(attribute)
			expressionAttributeValues[value] = &dynamodb.AttributeValue{S: aws.String(content)}
			updateExpression = updateExpression + assign(name, value)
		} else if overwrite {
			expressionAttributeNames[name] = aws.String(attribute)
			stale = append(stale, name)
		}
	}
	var invalidatedBy, reason, invalidationNote string
	if metadata != nil {
		invalidatedBy, reason, invalidationNote = metadata.InvalidatedBy, metadata.Reason, metadata.Note
	}
	attribution("#IB", ":ib", "invalidated_by", invalidatedBy)
	attribution("#IR", ":ir", "invalidation_reason", reason)
	attribution("#IN", ":in", "invalidation_note", invalidationNote)

	expressionAttributeNames["#M"] = aws.String("date_modified")
	expressionAttributeValues[":m"] = &dynamodb.AttributeValue{S: aws.String(now)}
	updateExpression = updateExpression + " #M = :m"
	if len(stale) > 0 {
		updateExpression = updateExpression + " REMOVE " + strings.Join(stale, ", ")
	}

	return expressionAttributeNames, expressionAttributeValues, updateExpression
}

// ErrSignatureModifiedConcurrently is returned when a record changed between its read and the
// conditional write built on that read
var ErrSignatureModifiedConcurrently = errors.New("signature modified concurrently")

// ValidateProjectRecord deliberately re-approves the record, invalidated or not: approval set, note
// appended, invalidation attribution removed, date_modified refreshed
func (repo repository) ValidateProjectRecord(ctx context.Context, signatureID, note string) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.ValidateProjectRecord",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}
	existing, err := repo.loadSignatureForValidation(ctx, f, signatureID)
	if err != nil {
		return err
	}
	if err := repo.writeValidation(ctx, f, existing, note, false); errors.Is(err, ErrSignatureModifiedConcurrently) {
		log.WithFields(f).Warnf("signature %s changed concurrently - re-validation not applied", signatureID)
		return fmt.Errorf("signature %s: %w", signatureID, err)
	} else if err != nil {
		return err
	}
	return nil
}

// ValidateProjectRecordUnlessInvalidated is the automatic variant (approval-list edits, auto-create):
// a record that is invalidated at read time, or gets invalidated before the write lands, is left alone
func (repo repository) ValidateProjectRecordUnlessInvalidated(ctx context.Context, signatureID, note string) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.ValidateProjectRecordUnlessInvalidated",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}
	existing, err := repo.loadSignatureForValidation(ctx, f, signatureID)
	if err != nil {
		return err
	}
	if signatureInvalidated(existing) {
		log.WithFields(f).Warnf("signature %s was invalidated meanwhile - not re-approving", signatureID)
		return nil
	}
	if err := repo.writeValidation(ctx, f, existing, note, true); errors.Is(err, ErrSignatureModifiedConcurrently) {
		log.WithFields(f).Warnf("signature %s changed concurrently - not re-approving", signatureID)
		return nil
	} else if err != nil {
		return err
	}
	return nil
}

func (repo repository) loadSignatureForValidation(ctx context.Context, f logrus.Fields, signatureID string) (*ItemSignature, error) {
	existing, lookupErr := repo.GetItemSignature(ctx, signatureID)
	if lookupErr != nil {
		log.WithFields(f).WithError(lookupErr).Warnf("error loading signature %s before re-validation", signatureID)
		return nil, lookupErr
	}
	if existing == nil {
		notFoundErr := fmt.Errorf("signature %s not found - unable to re-validate", signatureID)
		log.WithFields(f).Warn(notFoundErr.Error())
		return nil, notFoundErr
	}
	return existing, nil
}

func (repo repository) writeValidation(ctx context.Context, f logrus.Fields, existing *ItemSignature, note string, automatic bool) error {
	_, now := utils.CurrentTime()
	expressionAttributeNames, expressionAttributeValues, updateExpression, conditionExpression := validationUpdateExpression(existing, appendNote(existing.Note, note), now, automatic)

	input := &dynamodb.UpdateItemInput{
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(existing.SignatureID),
			},
		},
		ExpressionAttributeNames:  expressionAttributeNames,
		ExpressionAttributeValues: expressionAttributeValues,
		UpdateExpression:          &updateExpression,
		ConditionExpression:       &conditionExpression,
		TableName:                 aws.String(repo.signatureTableName),
	}

	_, updateErr := repo.dynamoDBClient.UpdateItemWithContext(ctx, input)
	if updateErr != nil {
		if aerr, ok := updateErr.(awserr.Error); ok && aerr.Code() == dynamodb.ErrCodeConditionalCheckFailedException {
			return ErrSignatureModifiedConcurrently
		}
		log.WithFields(f).Warnf("error updating signature_approved for signature_id : %s error : %v ", existing.SignatureID, updateErr)
		return updateErr
	}
	return nil
}

// the condition pins the write to the snapshot it was decided on: the record still exists and its
// note is unchanged; the automatic variant additionally requires the same approval and attribution.
// A pinned attribute may only be missing when it was read as its zero value
func validationUpdateExpression(existing *ItemSignature, note, now string, automatic bool) (map[string]*string, map[string]*dynamodb.AttributeValue, string, string) {
	expressionAttributeNames := map[string]*string{
		"#ID": aws.String("signature_id"),
		"#A":  aws.String("signature_approved"),
		"#S":  aws.String("note"),
		"#M":  aws.String("date_modified"),
		"#DI": aws.String("date_invalidated"),
		"#IB": aws.String("invalidated_by"),
		"#IR": aws.String("invalidation_reason"),
		"#IN": aws.String("invalidation_note"),
	}
	expressionAttributeValues := map[string]*dynamodb.AttributeValue{
		":a": {BOOL: aws.Bool(true)},
		":s": {S: aws.String(note)},
		":m": {S: aws.String(now)},
	}
	pin := func(name, placeholder string, read *dynamodb.AttributeValue, zero bool) string {
		expressionAttributeValues[placeholder] = read
		if zero {
			return " AND (attribute_not_exists(" + name + ") OR " + name + " = " + placeholder + ")"
		}
		return " AND " + name + " = " + placeholder
	}
	pinString := func(name, placeholder, read string) string {
		return pin(name, placeholder, &dynamodb.AttributeValue{S: aws.String(read)}, read == "")
	}
	updateExpression := "SET #A = :a, #S = :s, #M = :m REMOVE #DI, #IB, #IR, #IN"
	conditionExpression := "attribute_exists(#ID)" + pinString("#S", ":cs", existing.Note)
	if automatic {
		conditionExpression += pin("#A", ":ca", &dynamodb.AttributeValue{BOOL: aws.Bool(existing.SignatureApproved)}, !existing.SignatureApproved) +
			pinString("#DI", ":cdi", existing.DateInvalidated) + pinString("#IB", ":cib", existing.InvalidatedBy) +
			pinString("#IR", ":cir", existing.InvalidationReason) + pinString("#IN", ":cin", existing.InvalidationNote)
	}
	return expressionAttributeNames, expressionAttributeValues, updateExpression, conditionExpression
}

// appendNote joins the existing note and the addition with a single space, keeping whichever one is
// present when the other is blank
func appendNote(existing, addition string) string {
	existing = strings.TrimSpace(existing)
	addition = strings.TrimSpace(addition)
	switch {
	case existing == "":
		return addition
	case addition == "":
		return existing
	default:
		return existing + " " + addition
	}
}

// GetRemovalInvalidatedEmployeeSignatures returns the raw signed employee acknowledgments of the company
// under the CLA group - legacy cla and auto-created ecla rows alike - that are unapproved with approval
// list removal evidence only (#2980). The company index only supplies the signature ids: the rows are
// then read strongly consistently from the table and the classifier runs on each of them, so neither
// index lag nor per-user collapsing can hide an acknowledgment or a deliberate invalidation
func (repo repository) GetRemovalInvalidatedEmployeeSignatures(ctx context.Context, companyID, claGroupID string) ([]*ItemSignature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetRemovalInvalidatedEmployeeSignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"companyID":      companyID,
		"claGroupID":     claGroupID,
	}

	condition := expression.Key("signature_user_ccla_company_id").Equal(expression.Value(companyID)).
		And(expression.Key("signature_project_id").Equal(expression.Value(claGroupID)))
	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithProjection(expression.NamesList(expression.Name("signature_id"))).Build()
	if err != nil {
		log.WithFields(f).WithError(err).Warn("error building the employee signature query")
		return nil, err
	}

	queryInput := &dynamodb.QueryInput{
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String("signature-user-ccla-company-index"),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
	}

	var signatureIDs []string
	for {
		results, queryErr := repo.dynamoDBClient.QueryWithContext(ctx, queryInput)
		if queryErr != nil {
			log.WithFields(f).WithError(queryErr).Warn("error retrieving the employee signatures")
			return nil, queryErr
		}
		for _, item := range results.Items {
			if id := item["signature_id"]; id != nil && aws.StringValue(id.S) != "" {
				signatureIDs = append(signatureIDs, *id.S)
			}
		}
		if len(results.LastEvaluatedKey) == 0 {
			break
		}
		queryInput.ExclusiveStartKey = results.LastEvaluatedKey
	}

	rows, err := repo.getItemSignaturesConsistent(ctx, signatureIDs)
	if err != nil {
		log.WithFields(f).WithError(err).Warn("error reading the employee signatures")
		return nil, err
	}
	var candidates []*ItemSignature
	for _, row := range rows {
		if restorableEmployeeAcknowledgment(row, companyID, claGroupID) {
			candidates = append(candidates, row)
		}
	}
	log.WithFields(f).Debugf("found %d removal-invalidated employee signatures among %d", len(candidates), len(rows))
	return candidates, nil
}

// restorableEmployeeAcknowledgment reports whether the current base-table row is a signed employee acknowledgment of
// the company under the CLA group whose only invalidation evidence is an approval list removal; the index the row was
// found through is eventually consistent, so its scope is decided on the row itself
func restorableEmployeeAcknowledgment(row *ItemSignature, companyID, claGroupID string) bool {
	return row != nil && row.SignatureUserCompanyID == companyID && row.SignatureProjectID == claGroupID &&
		row.SignatureReferenceType == utils.SignatureReferenceTypeUser &&
		(row.SignatureType == utils.SignatureTypeCLA || row.SignatureType == utils.ClaTypeECLA) &&
		row.SignatureSigned && row.InvalidatedOnlyByApprovalListRemoval()
}

// BatchGetItem accepts at most 100 keys per call; keys it leaves unprocessed are retried with a growing pause
const (
	batchGetItemSize     = 100
	batchGetItemAttempts = 5
)

// getItemSignaturesConsistent reads the given signatures from the table with strongly consistent batch reads
func (repo repository) getItemSignaturesConsistent(ctx context.Context, signatureIDs []string) ([]*ItemSignature, error) {
	var rows []*ItemSignature
	for start := 0; start < len(signatureIDs); start += batchGetItemSize {
		end := min(start+batchGetItemSize, len(signatureIDs))
		keys := make([]map[string]*dynamodb.AttributeValue, 0, end-start)
		for _, signatureID := range signatureIDs[start:end] {
			keys = append(keys, map[string]*dynamodb.AttributeValue{"signature_id": {S: aws.String(signatureID)}})
		}
		requests := map[string]*dynamodb.KeysAndAttributes{
			repo.signatureTableName: {Keys: keys, ConsistentRead: aws.Bool(true)},
		}
		for attempt := 0; ; attempt++ {
			if attempt == batchGetItemAttempts {
				return nil, fmt.Errorf("%d signatures still unprocessed after %d batch read attempts", len(requests[repo.signatureTableName].Keys), attempt)
			}
			if attempt > 0 {
				time.Sleep(time.Duration(attempt) * 50 * time.Millisecond)
			}
			output, err := repo.dynamoDBClient.BatchGetItemWithContext(ctx, &dynamodb.BatchGetItemInput{RequestItems: requests})
			if err != nil {
				return nil, err
			}
			var page []*ItemSignature
			if err = dynamodbattribute.UnmarshalListOfMaps(output.Responses[repo.signatureTableName], &page); err != nil {
				return nil, err
			}
			rows = append(rows, page...)
			if pending := output.UnprocessedKeys[repo.signatureTableName]; pending == nil || len(pending.Keys) == 0 {
				break
			}
			requests = output.UnprocessedKeys
		}
	}
	return rows, nil
}

// RestoreRemovalInvalidatedEmployeeSignature re-approves an employee acknowledgment whose user an approval
// list re-add covers again (#2980). The row is re-read consistently and must still be the signed, unapproved,
// removal-only acknowledgment the decision was taken on; the write clears the attribution and appends the
// note, pinned to that exact snapshot, so a concurrent deliberate invalidation, deletion or replacement wins
// and the acknowledgment is reported as not restored
func (repo repository) RestoreRemovalInvalidatedEmployeeSignature(ctx context.Context, snapshot *ItemSignature, note string) (bool, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.RestoreRemovalInvalidatedEmployeeSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    snapshot.SignatureID,
	}

	existing, err := repo.GetItemSignatureConsistent(ctx, snapshot.SignatureID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("error loading signature %s before restoring it", snapshot.SignatureID)
		return false, err
	}
	switch {
	case existing == nil:
		log.WithFields(f).Warnf("signature %s no longer exists - not restoring", snapshot.SignatureID)
		return false, nil
	case existing.SignatureApproved:
		log.WithFields(f).Debugf("signature %s is already approved - nothing to restore", snapshot.SignatureID)
		return false, nil
	case !restorableEmployeeAcknowledgment(existing, snapshot.SignatureUserCompanyID, snapshot.SignatureProjectID) ||
		existing.SignatureReferenceID != snapshot.SignatureReferenceID:
		log.WithFields(f).Warnf("signature %s changed meanwhile - not restoring", snapshot.SignatureID)
		return false, nil
	}

	_, now := utils.CurrentTime()
	expressionAttributeNames, expressionAttributeValues, updateExpression, conditionExpression := validationUpdateExpression(existing, appendNote(existing.Note, note), now, true)
	conditionExpression += restorationPins(existing, expressionAttributeNames, expressionAttributeValues)

	input := &dynamodb.UpdateItemInput{
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(existing.SignatureID),
			},
		},
		ExpressionAttributeNames:  expressionAttributeNames,
		ExpressionAttributeValues: expressionAttributeValues,
		UpdateExpression:          &updateExpression,
		ConditionExpression:       &conditionExpression,
		TableName:                 aws.String(repo.signatureTableName),
	}

	if _, updateErr := repo.dynamoDBClient.UpdateItemWithContext(ctx, input); updateErr != nil {
		if aerr, ok := updateErr.(awserr.Error); ok && aerr.Code() == dynamodb.ErrCodeConditionalCheckFailedException {
			log.WithFields(f).Warnf("signature %s changed concurrently - not restoring", existing.SignatureID)
			return false, nil
		}
		log.WithFields(f).WithError(updateErr).Warnf("error restoring signature_approved for signature_id: %s", existing.SignatureID)
		return false, updateErr
	}
	log.WithFields(f).Infof("restored employee acknowledgment %s for user %s", existing.SignatureID, existing.SignatureReferenceID)
	return true, nil
}

// restorationPins extends the automatic validation condition with the signed state and identity of the
// acknowledgment, so the restore never lands on a replaced row
func restorationPins(existing *ItemSignature, names map[string]*string, values map[string]*dynamodb.AttributeValue) string {
	names["#SG"] = aws.String("signature_signed")
	values[":csg"] = &dynamodb.AttributeValue{BOOL: aws.Bool(true)}
	condition := " AND #SG = :csg"
	for _, pinned := range []struct{ name, placeholder, attribute, read string }{
		{"#RT", ":crt", "signature_reference_type", existing.SignatureReferenceType},
		{"#RID", ":crid", "signature_reference_id", existing.SignatureReferenceID},
		{"#PID", ":cpid", "signature_project_id", existing.SignatureProjectID},
		{"#CID", ":ccid", "signature_user_ccla_company_id", existing.SignatureUserCompanyID},
	} {
		names[pinned.name] = aws.String(pinned.attribute)
		values[pinned.placeholder] = &dynamodb.AttributeValue{S: aws.String(pinned.read)}
		if pinned.read == "" {
			condition += " AND (attribute_not_exists(" + pinned.name + ") OR " + pinned.name + " = " + pinned.placeholder + ")"
		} else {
			condition += " AND " + pinned.name + " = " + pinned.placeholder
		}
	}
	return condition
}

// GetProjectCompanyEmployeeSignatures returns a list of employee signatures for the specified project and specified company
func (repo repository) GetProjectCompanyEmployeeSignatures(ctx context.Context, params signatures.GetProjectCompanyEmployeeSignaturesParams, criteria *ApprovalCriteria) (*models.Signatures, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetProjectCompanyEmployeeSignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"projectID":      params.ProjectID,
		"companyID":      params.CompanyID,
		"nextKey":        aws.StringValue(params.NextKey),
		"sortOrder":      aws.StringValue(params.SortOrder),
	}

	totalCountChannel := make(chan int64, 1)
	go repo.getProjectCompanyEmployeeSignatureCount(ctx, params, criteria, totalCountChannel)

	pageSize := int64(HugePageSize)
	if params.PageSize != nil {
		pageSize = utils.Int64Value(params.PageSize)
	}
	f["pageSize"] = pageSize

	// This is the keys we want to match
	condition := expression.Key("signature_user_ccla_company_id").Equal(expression.Value(params.CompanyID)).And(
		expression.Key("signature_project_id").Equal(expression.Value(params.ProjectID)))

	var filterAdded bool
	var filter expression.ConditionBuilder

	if criteria != nil && criteria.GitHubUsername != "" {
		//log.WithFields(f).Debugf("adding GitHub username criteria filter for: %s ", criteria.GitHubUsername)
		filter = addAndCondition(filter, expression.Name(SignatureUserGitHubUsername).Equal(expression.Value(criteria.GitHubUsername)), &filterAdded)
	}

	if criteria != nil && criteria.GitlabUsername != "" {
		//log.WithFields(f).Debugf("adding GitLab username criteria filter for :%s ", criteria.GitlabUsername)
		filter = addAndCondition(filter, expression.Name(SignatureUserGitlabUsername).Equal(expression.Value(criteria.GitlabUsername)), &filterAdded)
	}

	if criteria != nil && criteria.UserEmail != "" {
		//log.WithFields(f).Debugf("adding useremail criteria filter for : %s ", criteria.UserEmail)
		filter = addAndCondition(filter, expression.Name("user_email").Equal(expression.Value(criteria.UserEmail)), &filterAdded)
	}

	if params.SearchTerm != nil {
		log.WithFields(f).Debugf("adding search term criteria filter for : %s ", *params.SearchTerm)
		searchExpression := expression.Name("user_name").Contains(*params.SearchTerm).
			Or(expression.Name("user_email").Contains(*params.SearchTerm)).
			Or(expression.Name("user_github_username").Contains(*params.SearchTerm)).
			Or(expression.Name("user_gitlab_username").Contains(*params.SearchTerm)).
			Or(expression.Name("user_lf_username").Contains(*params.SearchTerm))
		filter = addAndCondition(filter, searchExpression, &filterAdded)
	}

	beforeQuery, _ := utils.CurrentTime()
	//log.WithFields(f).Debugf("running signature query on table: %s", repo.signatureTableName)
	// Use the nice builder to create the expression
	expressionBuilder := expression.NewBuilder().WithKeyCondition(condition).WithProjection(buildProjection())
	if filterAdded {
		expressionBuilder = expressionBuilder.WithFilter(filter)
	}
	expr, err := expressionBuilder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project signature ID query, project: %s, error: %v",
			params.ProjectID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String("signature-user-ccla-company-index"), // Name of a secondary index to scan
		Limit:                     aws.Int64(pageSize),
	}

	if filterAdded {
		queryInput.FilterExpression = expr.Filter()
	}

	// If we have the next key, set the exclusive start key value
	if params.NextKey != nil {
		log.WithFields(f).Debugf("Received a nextKey, value: %s", *params.NextKey)
		// The primary key of the first item that this operation will evaluate.
		// and the query key (if not the same)
		queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: params.NextKey,
			},
			"signature_user_ccla_company_id": {
				S: &params.CompanyID,
			},
			"signature_project_id": {
				S: &params.ProjectID,
			},
		}
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project company employee signature ID for project: %s with company: %s, error: %v",
				params.ProjectID, params.CompanyID, errQuery)
			return nil, errQuery
		}

		// Convert the list of DB models to a list of response models
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, params.ProjectID, LoadACLDetails)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for employee signatures with project %s with company: %s, error: %v",
				params.ProjectID, params.CompanyID, modelErr)
			return nil, modelErr
		}

		// Add to the signature response model to the list
		sigs = append(sigs, signatureList...)

		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}

		if int64(len(sigs)) >= pageSize {
			break
		}
	}
	log.WithFields(f).Debugf("finished signature query on table: %s - duration: %+v", repo.signatureTableName, time.Since(beforeQuery))

	// remove duplicate values
	sigs = getLatestSignatures(sigs)

	// Meta-data for the response
	if int64(len(sigs)) > pageSize {
		sigs = sigs[0:pageSize]
		lastEvaluatedKey = sigs[pageSize-1].SignatureID
	}

	totalCount := <-totalCountChannel
	return &models.Signatures{
		ProjectID:      params.ProjectID,
		ResultCount:    int64(len(sigs)),
		TotalCount:     totalCount,
		LastKeyScanned: lastEvaluatedKey,
		Signatures:     sigs,
	}, nil
}

func getLatestSignatures(signatures []*models.Signature) []*models.Signature {
	f := logrus.Fields{
		"functionName": "v1.signatures.repository.getLatestSignatures",
	}

	signatureMap := make(map[string]*models.Signature)
	result := []*models.Signature{}

	log.WithFields(f).Debug("get latest signatures per contributor...")

	for _, signature := range signatures {
		if _, ok := signatureMap[signature.SignatureReferenceID]; !ok {
			log.WithFields(f).Debugf("adding signature: %s to map", signature.SignatureReferenceID)
			signatureMap[signature.SignatureReferenceID] = signature
		} else {
			if signature.Modified > signatureMap[signature.SignatureReferenceID].Modified {
				signatureMap[signature.SignatureReferenceID] = signature
			}
		}
	}

	log.WithFields(f).Debugf("signature Map: %+v", signatureMap)

	for _, signature := range signatureMap {
		result = append(result, signature)
	}

	return result
}

type EmployeeModel struct {
	Signature *models.Signature
	User      *models.User
	// Invalidated is set when the record still carries invalidation evidence - such records are
	// left alone by the auto-create ECLA flows and need an explicit re-approval
	Invalidated bool
}

// signatureInvalidated reports whether a not-approved record carries invalidation evidence: any of
// the attribution attributes, or the legacy "Signature invalidated ..." note, which is the only
// marker the pre-M2 approval-list removals wrote
func signatureInvalidated(sig *ItemSignature) bool {
	if sig == nil || sig.SignatureApproved {
		return false
	}
	return sig.DateInvalidated != "" || sig.InvalidatedBy != "" || sig.InvalidationReason != "" || sig.InvalidationNote != "" ||
		strings.Contains(strings.ToLower(sig.Note), "invalidated")
}

// invalidatedSignatureIDs returns the IDs of the query output items that signatureInvalidated flags
func invalidatedSignatureIDs(items []map[string]*dynamodb.AttributeValue) (map[string]bool, error) {
	var dbSignatures []ItemSignature
	if err := dynamodbattribute.UnmarshalListOfMaps(items, &dbSignatures); err != nil {
		return nil, err
	}
	flagged := map[string]bool{}
	for i := range dbSignatures {
		if signatureInvalidated(&dbSignatures[i]) {
			flagged[dbSignatures[i].SignatureID] = true
		}
	}
	return flagged, nil
}

func (repo repository) GetProjectCompanyEmployeeSignature(ctx context.Context, companyModel *models.Company, claGroupModel *models.ClaGroup, employeeUserModel *models.User, wg *sync.WaitGroup, resultChannel chan<- *EmployeeModel, errorChannel chan<- error) {
	defer wg.Done()

	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetProjectCompanyEmployeeSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}
	if claGroupModel != nil {
		f["projectID"] = claGroupModel.ProjectID
		f["projectName"] = claGroupModel.ProjectName
	}
	if companyModel != nil {
		f["companyID"] = companyModel.CompanyID
		f["companyName"] = companyModel.CompanyName
	}
	if employeeUserModel != nil {
		f["employeeUserID"] = employeeUserModel.UserID
		f["employeeUserName"] = employeeUserModel.Username
		f["employeeEmails"] = strings.Join(employeeUserModel.Emails, ",")
	}

	if companyModel == nil || claGroupModel == nil || employeeUserModel == nil {
		resultChannel <- nil
		return
	}

	condition := expression.Key("signature_project_id").Equal(expression.Value(claGroupModel.ProjectID)).
		And(expression.Key("signature_reference_id").Equal(expression.Value(employeeUserModel.UserID)))
	filter := expression.Name("signature_user_ccla_company_id").Equal(expression.Value(companyModel.CompanyID))

	log.WithFields(f).Debugf("running employee signature query on table: %s", repo.signatureTableName)
	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithFilter(filter).WithProjection(buildInvalidationAwareProjection()).Build()
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("error building expression for employee signature query, company model: %+v, CLA group model: %+v, employee model: %+v",
			companyModel, claGroupModel, employeeUserModel)
		errorChannel <- err
		return
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		FilterExpression:          expr.Filter(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(SignatureProjectReferenceIndex),
		Limit:                     aws.Int64(100),
	}

	var items []map[string]*dynamodb.AttributeValue
	for {
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).WithError(errQuery).Warnf("error retrieving project company employee acknowledgment record for company model: %+v, CLA group model: %+v, employee model: %+v",
				companyModel, claGroupModel, employeeUserModel)
			errorChannel <- errQuery
			return
		}
		if results != nil {
			items = append(items, results.Items...)
		}
		if results == nil || results.LastEvaluatedKey["signature_id"] == nil {
			break
		}
		queryInput.ExclusiveStartKey = results.LastEvaluatedKey
	}

	if len(items) == 0 {
		log.WithFields(f).Debug("No ecla records found!")
		resultChannel <- &EmployeeModel{
			Signature: nil,
			User:      employeeUserModel,
		}
		return
	}
	log.WithFields(f).Debugf("returned %d results", len(items))
	// Convert the list of DB models to a list of response models
	signatureList, modelErr := repo.buildProjectSignatureModels(ctx, &dynamodb.QueryOutput{Items: items}, claGroupModel.ProjectID, LoadACLDetails)
	if modelErr != nil {
		log.WithFields(f).WithError(modelErr).Warnf("error converting DB model to response model for project company employee acknowledgment record for company model: %+v, CLA group model: %+v, employee model: %+v",
			companyModel, claGroupModel, employeeUserModel)
		errorChannel <- modelErr
		return
	}

	if len(signatureList) == 0 {
		resultChannel <- nil
		return
	}

	if len(signatureList) > 1 {
		log.WithFields(f).Warnf("found more than one signature for employee company model: %+v, CLA group model: %+v, employee model: %+v",
			companyModel, claGroupModel, employeeUserModel)
	}

	invalidated, flagErr := invalidatedSignatureIDs(items)
	if flagErr != nil {
		log.WithFields(f).WithError(flagErr).Warnf("error reading the invalidation attributes of the employee acknowledgment record for company model: %+v, CLA group model: %+v, employee model: %+v",
			companyModel, claGroupModel, employeeUserModel)
		errorChannel <- flagErr
		return
	}

	// An invalidated acknowledgment must not shadow a later re-acknowledgment; it is only reported as the user's
	// record (flagged Invalidated) when every record of the user was invalidated.
	selected := signatureList[0]
	for _, candidate := range signatureList {
		if !invalidated[candidate.SignatureID] {
			selected = candidate
			break
		}
	}

	resultChannel <- &EmployeeModel{
		Signature:   selected,
		User:        employeeUserModel,
		Invalidated: invalidated[selected.SignatureID],
	}
}

// CreateProjectCompanyEmployeeSignature creates a new project employee signature using the provided details
func (repo repository) CreateProjectCompanyEmployeeSignature(ctx context.Context, companyModel *models.Company, claGroupModel *models.ClaGroup, employeeUserModel *models.User) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.CreateProjectCompanyEmployeeSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}
	if claGroupModel != nil {
		f["projectID"] = claGroupModel.ProjectID
		f["projectName"] = claGroupModel.ProjectName
	}
	if companyModel != nil {
		f["companyID"] = companyModel.CompanyID
		f["companyName"] = companyModel.CompanyName
	}
	if employeeUserModel != nil {
		f["employeeUserID"] = employeeUserModel.UserID
		f["employeeUserName"] = employeeUserModel.Username
		f["employeeEmails"] = strings.Join(employeeUserModel.Emails, ",")
	}

	var wg sync.WaitGroup
	resultChan := make(chan *EmployeeModel, 1)
	errorChan := make(chan error, 1)

	wg.Add(1)
	go repo.GetProjectCompanyEmployeeSignature(ctx, companyModel, claGroupModel, employeeUserModel, &wg, resultChan, errorChan)

	go func() {
		wg.Wait()
		close(resultChan)
		close(errorChan)
	}()

	for result := range resultChan {
		if result != nil {
			existingSig := result.Signature
			// If exists, need to update
			if existingSig != nil {
				log.WithFields(f).Debug("found existing employee acknowledgment")
				if result.Invalidated {
					log.WithFields(f).Debugf("existing employee acknowledgment %s was invalidated - leaving it alone, it needs an explicit re-approval", existingSig.SignatureID)
					return nil
				}
				if !existingSig.SignatureApproved {
					log.WithFields(f).Debugf("found existing employee acknowledgment, but not currently approved.")
					validateRecordErr := repo.ValidateProjectRecordUnlessInvalidated(ctx, existingSig.SignatureID, fmt.Sprintf(" Enabled previously disabled employee acknowledgment via CLA Manager approval list edit with auto-enable feature flag configured on %s.", utils.CurrentSimpleDateTimeString()))
					if validateRecordErr != nil {
						return validateRecordErr
					}
					return nil
				}

				return nil
			}
		}
	}

	for err := range errorChan {
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("error looking up the employee acknowledgment for company model: %+v, CLA group model: %+v, employee model: %+v - not creating one",
				companyModel, claGroupModel, employeeUserModel)
			return err
		}
	}

	log.WithFields(f).Debugf("creating project company employee signature for project: %+v, company: %+v, employee: %+v", claGroupModel, companyModel, employeeUserModel)

	// If not exists, need to create
	// No existing records - create one
	_, currentTime := utils.CurrentTime()
	newSignatureID, err := uuid.NewV4()
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("Unable to generate a UUID for signature record")
		return err
	}

	newSignature := &SignatureDynamoDB{
		SignatureID:                   newSignatureID.String(),
		SignatureProjectID:            claGroupModel.ProjectID,
		AutoCreateECLA:                false,
		SignatureType:                 utils.ClaTypeECLA,
		ProjectName:                   claGroupModel.ProjectName,
		ProjectSFID:                   claGroupModel.ProjectExternalID,
		CompanyName:                   companyModel.CompanyName,
		CompanyID:                     companyModel.CompanyID,
		CompanySFID:                   companyModel.CompanyExternalID,
		SignatureUserCCLACompanyID:    companyModel.CompanyID,
		ProjectID:                     claGroupModel.ProjectID,
		SignatureReferenceID:          employeeUserModel.UserID,
		SignatureApproved:             true,
		SignatureSigned:               true,
		SignatureEmbargoAcked:         true,
		SignatureDocumentMajorVersion: 2,
		SignatureDocumentMinorVersion: 0,
		SigTypeSignedApprovedID:       fmt.Sprintf("ecla#true#true#%s", companyModel.CompanyID),
		SignatureReferenceType:        utils.SignatureReferenceTypeUser,
		SignatureACL:                  []string{},
		SignedOn:                      currentTime,
		DateCreated:                   currentTime,
		DateModified:                  currentTime,
		Version:                       "v1",
		UserGitHubUsername:            employeeUserModel.GithubUsername,
		UserGitLabUsername:            employeeUserModel.GitlabUsername,
		Note:                          fmt.Sprintf("automatically created employee ackowledgement via CLA Manager approval list edit/update with auto_create_ecla feature flag set to true on %+v.", currentTime),
	}

	// Try to figure out the employee's name
	// Signature Reference Name fields MUST have a value - cannot be nil because it is indexed (we have a separate index for these columns)
	employeeUserName := employeeUserModel.Username
	if employeeUserName == "" {
		if employeeUserModel.LfUsername != "" {
			employeeUserName = employeeUserModel.LfUsername
		} else if employeeUserModel.GithubUsername != "" {
			employeeUserName = employeeUserModel.GithubUsername
		} else if employeeUserModel.GitlabUsername != "" {
			employeeUserName = employeeUserModel.GitlabUsername
		} else if employeeUserModel.LfEmail != "" {
			employeeUserName = employeeUserModel.LfEmail.String()
		} else if len(employeeUserModel.Emails) > 0 {
			employeeUserName = employeeUserModel.Emails[0]
		}
	}
	if employeeUserName != "" {
		newSignature.SignatureReferenceName = employeeUserName
		newSignature.SignatureReferenceNameLower = strings.ToLower(employeeUserName)
	}

	av, marshalErr := dynamodbattribute.MarshalMap(newSignature)
	if marshalErr != nil {
		log.WithFields(f).WithError(marshalErr).Warn("unable to create new signature record")
		return marshalErr
	}

	_, putErr := repo.dynamoDBClient.PutItem(&dynamodb.PutItemInput{
		Item:      av,
		TableName: aws.String(repo.signatureTableName),
	})
	if putErr != nil {
		log.WithFields(f).WithError(putErr).Warn("cannot create new signature record")
		return putErr
	}
	// Log the event
	eventDataCreated := events.EmployeeSignatureCreatedEventData{
		ProjectName:      claGroupModel.ProjectName,
		ProjectID:        claGroupModel.ProjectID,
		CompanyName:      companyModel.CompanyName,
		CompanyID:        companyModel.CompanyID,
		EmployeeUserID:   employeeUserModel.UserID,
		EmployeeUserName: employeeUserName,
	}
	log.WithFields(f).Debugf("logging event: %+v", eventDataCreated)
	eventArgs := &events.LogEventArgs{
		EventType:  events.EmployeeSignatureCreated,
		ProjectID:  claGroupModel.ProjectID,
		UserID:     employeeUserModel.UserID,
		LfUsername: employeeUserModel.LfUsername,
		EventData:  &eventDataCreated,
		CLAGroupID: claGroupModel.ProjectID,
	}
	log.WithFields(f).Debugf("logging event: %+v", eventArgs)
	repo.eventsService.LogEvent(eventArgs)
	eventDataSigned := events.EmployeeSignatureSignedEventData{
		ProjectName:      claGroupModel.ProjectName,
		ProjectID:        claGroupModel.ProjectID,
		CompanyName:      companyModel.CompanyName,
		CompanyID:        companyModel.CompanyID,
		EmployeeUserID:   employeeUserModel.UserID,
		EmployeeUserName: employeeUserName,
	}
	log.WithFields(f).Debugf("logging event: %+v", eventDataSigned)
	eventArgs = &events.LogEventArgs{
		EventType:  events.EmployeeSignatureSigned,
		ProjectID:  claGroupModel.ProjectID,
		UserID:     employeeUserModel.UserID,
		LfUsername: employeeUserModel.LfUsername,
		EventData:  &eventDataSigned,
		CLAGroupID: claGroupModel.ProjectID,
	}
	log.WithFields(f).Debugf("logging event: %+v", eventArgs)
	repo.eventsService.LogEvent(eventArgs)
	err = github.UpdateCacheAfterSignature(ctx, employeeUserModel, claGroupModel.ProjectID)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("unable to update cache for user: %s, project ID: %s", employeeUserName, claGroupModel.ProjectID)
	}
	return nil
}

// getProjectCompanyEmployeeSignatureCount returns the total count of employee signatures for the specified project and specified company
func (repo repository) getProjectCompanyEmployeeSignatureCount(ctx context.Context, params signatures.GetProjectCompanyEmployeeSignaturesParams, criteria *ApprovalCriteria, responseChannel chan int64) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.getProjectCompanyEmployeeSignatureCount",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"projectID":      params.ProjectID,
		"companyID":      params.CompanyID,
		"nextKey":        aws.StringValue(params.NextKey),
		"sortOrder":      aws.StringValue(params.SortOrder),
	}

	// Ignore the provided page count in the parameters - we're focused on getting the total count
	pageSize := int64(HugePageSize)
	f["pageSize"] = pageSize

	// This is the keys we want to match
	condition := expression.Key("signature_user_ccla_company_id").Equal(expression.Value(params.CompanyID)).And(
		expression.Key("signature_project_id").Equal(expression.Value(params.ProjectID)))

	var filterAdded bool
	var filter expression.ConditionBuilder

	if criteria != nil && criteria.GitHubUsername != "" {
		filter = addAndCondition(filter, expression.Name(SignatureUserGitHubUsername).Equal(expression.Value(criteria.GitHubUsername)), &filterAdded)
	}

	if criteria != nil && criteria.GitHubUsername != "" {
		filter = addAndCondition(filter, expression.Name(SignatureUserGitlabUsername).Equal(expression.Value(criteria.GitlabUsername)), &filterAdded)
	}

	if criteria != nil && criteria.UserEmail != "" {
		filter = addAndCondition(filter, expression.Name("user_email").Equal(expression.Value(criteria.UserEmail)), &filterAdded)
	}

	beforeQuery, _ := utils.CurrentTime()
	log.WithFields(f).Debugf("running total signature count query on table: %s", repo.signatureTableName)
	// Use the nice builder to create the expression
	expressionBuilder := expression.NewBuilder().WithKeyCondition(condition).WithProjection(buildCountProjection())
	if filterAdded {
		expressionBuilder = expressionBuilder.WithFilter(filter)
	}
	expr, err := expressionBuilder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for project signature ID query, project: %s, error: %v",
			params.ProjectID, err)
		responseChannel <- 0
		return
	}

	// Assemble the query input parameters - ignore the provided exclusive start key, we're only interested in the total count
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		// FilterExpression:          expr.Filter(),
		ProjectionExpression: expr.Projection(),
		TableName:            aws.String(repo.signatureTableName),
		IndexName:            aws.String("signature-user-ccla-company-index"), // Name of a secondary index to scan
		Limit:                aws.Int64(pageSize),
	}

	if filterAdded {
		queryInput.FilterExpression = expr.Filter()
	}

	var lastEvaluatedKey string
	var totalCount int64

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving project company employee signature ID for project: %s with company: %s, error: %v",
				params.ProjectID, params.CompanyID, errQuery)
			responseChannel <- 0
			return
		}

		// Add to our total count
		totalCount += *results.Count

		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}
	}
	log.WithFields(f).Debugf("finished signature total count query on table: %s - duration: %+v", repo.signatureTableName, time.Since(beforeQuery))

	responseChannel <- totalCount
}

// GetCompanySignatures returns a list of company signatures for the specified company
func (repo repository) GetCompanySignatures(ctx context.Context, params signatures.GetCompanySignaturesParams, pageSize int64, loadACL bool) (*models.Signatures, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetCompanySignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}

	// This is the keys we want to match
	condition := expression.Key("signature_reference_id").Equal(expression.Value(params.CompanyID))

	var filterAdded bool
	var filter expression.ConditionBuilder
	filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)

	if params.SignatureType != nil {
		filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(*params.SignatureType)), &filterAdded)
	}

	// Use the nice builder to create the expression
	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithFilter(filter).WithProjection(buildProjection()).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for company signature query, companyID: %s, error: %v",
			params.CompanyID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		FilterExpression:          expr.Filter(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String("reference-signature-index"), // Name of a secondary index to scan
		//Limit:                     aws.Int64(pageSize),                   // The maximum number of items to evaluate (not necessarily the number of matching items)
	}

	// If we have the next key, set the exclusive start key value
	if params.NextKey != nil {
		log.WithFields(f).Debugf("Received a nextKey, value: %s", *params.NextKey)
		// The primary key of the first item that this operation will evaluate.
		// and the query key (if not the same)
		queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: params.NextKey,
			},
			"signature_reference_id": {
				S: &params.CompanyID,
			},
		}
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		//log.WithFields(f).Debugf("Running signature project company query using queryInput: %+v", queryInput)
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving company signature ID for company: %s with company: %s, error: %v",
				params.CompanyID, params.CompanyID, errQuery)
			return nil, errQuery
		}

		// Convert the list of DB models to a list of response models
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, "", loadACL)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures with company: %s, error: %v",
				params.CompanyID, modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		// log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey["signature_id"])
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}

		if int64(len(sigs)) >= pageSize {
			break
		}
	}

	// How many total records do we have - may not be up-to-date as this value is updated only periodically
	describeTableInput := &dynamodb.DescribeTableInput{
		TableName: &repo.signatureTableName,
	}
	describeTableResult, err := repo.dynamoDBClient.DescribeTable(describeTableInput)
	if err != nil {
		log.WithFields(f).Warnf("error retrieving total record count for company: %s/%s, error: %v",
			params.CompanyID, *params.CompanyName, err)
		return nil, err
	}
	if int64(len(sigs)) > pageSize {
		sigs = sigs[0:pageSize]
		lastEvaluatedKey = sigs[pageSize-1].SignatureID
	}

	// Meta-data for the response
	totalCount := *describeTableResult.Table.ItemCount

	return &models.Signatures{
		ProjectID:      "",
		ResultCount:    int64(len(sigs)),
		TotalCount:     totalCount,
		LastKeyScanned: lastEvaluatedKey,
		Signatures:     sigs,
	}, nil
}

// GetCompanyIDsWithSignedCorporateSignatures returns a list of company IDs that have signed a CLA agreement
func (repo repository) GetCompanyIDsWithSignedCorporateSignatures(ctx context.Context, claGroupID string) ([]SignatureCompanyID, error) {
	f := logrus.Fields{
		"functionName":             "v1.signatures.repository.GetCompanyIDsWithSignedCorporateSignatures",
		"claGroupID":               claGroupID,
		"signature_project_id":     claGroupID,
		"signature_type":           "ccla",
		"signature_reference_type": "company",
		"signature_signed":         "true",
		"signature_approved":       "true",
		"tableName":                repo.signatureTableName,
		"stage":                    repo.stage,
	}

	// These are the keys we want to match
	condition := expression.Key("signature_project_id").Equal(expression.Value(claGroupID))

	var filterAdded bool
	var filter expression.ConditionBuilder

	filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCCLA)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeCompany)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)
	// Check for approved signatures
	filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)

	// Batch size
	limit := int64(100)

	// Use the nice builder to create the expression - this one uses a simple projection with only the signature id (required) and company id - which is the signature reference id field
	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithFilter(filter).WithProjection(buildCompanyIDProjection()).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression, error: %v", err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		FilterExpression:          expr.Filter(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String("project-signature-index"), // Name of a secondary index to scan
		Limit:                     aws.Int64(limit),
	}

	var companyIDs []SignatureCompanyID
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving signature record, error: %v", errQuery)
			return nil, errQuery
		}

		companyIDList, buildErr := repo.buildCompanyIDList(ctx, results)
		if buildErr != nil {
			log.WithFields(f).Warnf("problem converting db model to list of company IDs, error: %+v", buildErr)
			return nil, buildErr
		}

		// Convert the list of DB models to a list of response models
		companyIDs = append(companyIDs, companyIDList...)

		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
				"signature_id": {
					S: aws.String(lastEvaluatedKey),
				},
				"signature_project_id": {
					S: &claGroupID,
				},
			}
		} else {
			lastEvaluatedKey = ""
		}
	}

	return companyIDs, nil
}

// GetUserSignatures returns a list of user signatures for the specified user
func (repo repository) GetUserSignatures(ctx context.Context, params signatures.GetUserSignaturesParams, pageSize int64, projectID *string) (*models.Signatures, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetUserSignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}
	// This is the keys we want to match
	condition := expression.Key("signature_reference_id").Equal(expression.Value(params.UserID))

	filterExpression := expression.Name("signature_user_ccla_company_id").AttributeNotExists()

	// Check for approved signatures
	expressionBuilder := expression.NewBuilder().WithKeyCondition(condition).WithProjection(buildProjection())

	if projectID != nil {
		filterExpression = filterExpression.And(expression.Name("signature_project_id").Equal(expression.Value(*projectID)))
	}

	expressionBuilder = expressionBuilder.WithFilter(filterExpression)

	// Use the nice builder to create the expression
	expr, err := expressionBuilder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for user signature query, userID: %s, error: %v",
			params.UserID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		FilterExpression:          expr.Filter(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(SignatureReferenceIndex), // Name of a secondary index to scan
		Limit:                     aws.Int64(pageSize),                 // The maximum number of items to evaluate (not necessarily the number of matching items)
	}

	// If we have the next key, set the exclusive start key value
	if params.NextKey != nil {
		log.WithFields(f).Debugf("Received a nextKey, value: %s", *params.NextKey)
		// The primary key of the first item that this operation will evaluate.
		// and the query key (if not the same)
		queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: params.NextKey,
			},
			"signature_reference_id": {
				S: &params.UserID,
			},
		}
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string

	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving user signatures for user: %s/%s, error: %v",
				params.UserID, *params.UserName, errQuery)
			return nil, errQuery
		}

		log.WithFields(f).Debugf("query results count: %d", len(results.Items))

		// Convert the list of DB models to a list of response models
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, "", LoadACLDetails)
		if modelErr != nil {
			log.WithFields(f).Warnf("error converting DB model to response model for signatures for user %s/%s, error: %v",
				params.UserID, *params.UserName, modelErr)
			return nil, modelErr
		}

		// Add to the signatures response model to the list
		sigs = append(sigs, signatureList...)

		// log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey["signature_id"])
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}

		if int64(len(sigs)) >= pageSize {
			break
		}
	}

	// How many total records do we have - may not be up-to-date as this value is updated only periodically
	describeTableInput := &dynamodb.DescribeTableInput{
		TableName: &repo.signatureTableName,
	}
	describeTableResult, err := repo.dynamoDBClient.DescribeTable(describeTableInput)
	if err != nil {
		log.WithFields(f).Warnf("error retrieving total record count for user: %s/%s, error: %v",
			params.UserID, *params.UserName, err)
		return nil, err
	}

	// Meta-data for the response
	totalCount := *describeTableResult.Table.ItemCount

	return &models.Signatures{
		ProjectID:      "",
		ResultCount:    int64(len(sigs)),
		TotalCount:     totalCount,
		LastKeyScanned: lastEvaluatedKey,
		Signatures:     sigs,
	}, nil
}

func (repo repository) AddCLAManager(ctx context.Context, signatureID, claManagerID string) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.AddCLAManager",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
		"claManagerID":   claManagerID,
	}
	aclEntries, found, err := repo.getSignatureACLRecord(ctx, signatureID)
	if err != nil {
		log.WithFields(f).Warnf("unable to fetch signature by ID: %s, error: %+v", signatureID, err)
		return nil, err
	}

	if !found {
		log.WithFields(f).Warnf("unable to fetch signature by ID: %s - record not found", signatureID)
		return nil, nil
	}

	for _, manager := range aclEntries {
		if claManagerID == manager {
			return nil, errors.New("manager already in signature ACL")
		}
	}

	// A record without signature_acl starts a one-entry set here
	aclEntries = append(aclEntries, claManagerID)
	log.WithFields(f).Debugf("To be updated ACL List : %+v", aclEntries)

	_, now := utils.CurrentTime()

	input := &dynamodb.UpdateItemInput{
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames: map[string]*string{
			"#ID": aws.String("signature_id"),
			"#A":  aws.String("signature_acl"),
			"#M":  aws.String("date_modified"),
		},
		ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{
			":a": {
				SS: aws.StringSlice(aclEntries),
			},
			":m": {
				S: aws.String(now),
			},
		},
		ConditionExpression: aws.String("attribute_exists(#ID)"),
		UpdateExpression:    aws.String("SET #A = :a, #M = :m"),
		TableName:           aws.String(fmt.Sprintf("cla-%s-signatures", repo.stage)),
	}

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if isConditionalCheckFailed(updateErr) {
		log.WithFields(f).Warnf("add CLA manager - signature ID: %s was deleted before the ACL write", signatureID)
		return nil, nil
	}
	if updateErr != nil {
		log.WithFields(f).Warnf("add CLA manager - unable to update request with new ACL entry of '%s' for signature ID: %s, error: %v",
			claManagerID, signatureID, updateErr)
		return nil, updateErr
	}

	// Load the updated document and return it
	sigModel, err := repo.GetSignature(ctx, signatureID)
	if err != nil {
		log.WithFields(f).Warnf("unable to fetch signature by ID: %s - record not found", signatureID)
		return nil, err
	}

	return sigModel, nil
}

func (repo repository) RemoveCLAManager(ctx context.Context, signatureID, claManagerID string) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.RemoveCLAManager",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
		"claManagerID":   claManagerID,
	}
	aclEntries, err := repo.GetSignatureACL(ctx, signatureID)
	if err != nil {
		log.WithFields(f).Warnf("unable to fetch signature by ID: %s, error: %+v", signatureID, err)
		return nil, err
	}

	if aclEntries == nil {
		log.WithFields(f).Warnf("unable to fetch signature by ID: %s - record not found", signatureID)
		return nil, nil
	}

	// A bit of logic to determine if the manager is listed and to build the new list without the specified manager
	found := false
	var updateEntries []string
	for _, manager := range aclEntries {
		if claManagerID == manager {
			found = true
		} else {
			updateEntries = append(updateEntries, manager)
		}
	}

	if !found {
		return nil, fmt.Errorf("manager ID: %s not found in signature ACL", claManagerID)
	}

	_, now := utils.CurrentTime()

	input := &dynamodb.UpdateItemInput{
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames: map[string]*string{
			"#A": aws.String("signature_acl"),
			"#M": aws.String("date_modified"),
		},
		ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{
			":a": {
				SS: aws.StringSlice(updateEntries),
			},
			":m": {
				S: aws.String(now),
			},
		},
		UpdateExpression: aws.String("SET #A = :a, #M = :m"),
		TableName:        aws.String(fmt.Sprintf("cla-%s-signatures", repo.stage)),
	}

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("remove CLA manager - unable to remove ACL entry of '%s' for signature ID: %s, error: %v",
			claManagerID, signatureID, updateErr)
		return nil, updateErr
	}

	// Load the updated document and return it
	sigModel, err := repo.GetSignature(ctx, signatureID)
	if err != nil {
		log.WithFields(f).Warnf("unable to fetch signature by ID: %s - record not found", signatureID)
		return nil, err
	}

	return sigModel, nil
}

// UpdateApprovalList updates the specified project/company signature with the updated approval list information
func (repo repository) UpdateApprovalList(ctx context.Context, claManager *models.User, claGroupModel *models.ClaGroup, companyID string, params *models.ApprovalList, eventArgs *events.LogEventArgs) (*models.Signature, error) { // nolint

	projectID := claGroupModel.ProjectID
	f := logrus.Fields{
		"functionName": "v1.signatures.repository.UpdateApprovalList",
		"projectID":    projectID,
		"companyID":    companyID,
	}
	log.WithFields(f).Debug("querying database for approval list details")

	approved, signed := true, true

	// Get CCLA signature - For Approval List info
	cclaSignature, err := repo.GetCorporateSignature(ctx, projectID, companyID, &approved, &signed)
	if err != nil || cclaSignature == nil {
		msg := fmt.Sprintf("unable to get corporate signature for CLA Group: %s and company: %s", projectID, companyID)
		log.WithFields(f).Warn(msg)
		return nil, errors.New(msg)
	}

	signatureID := cclaSignature.SignatureID

	lock, unlock, lockErr := repo.lockApprovalList(ctx, signatureID)
	if lockErr != nil {
		log.WithFields(f).WithError(lockErr).Warnf("unable to lock the approval lists of signature: %s", signatureID)
		return nil, lockErr
	}
	defer unlock()
	if storedErr := repo.loadStoredApprovalLists(ctx, cclaSignature); storedErr != nil {
		log.WithFields(f).WithError(storedErr).Warnf("unable to read the approval lists of signature: %s", signatureID)
		return nil, storedErr
	}

	// Get CLA Manager
	var cclaManagers []ClaManagerInfoParams
	for i := range cclaSignature.SignatureACL {
		cclaManagers = append(cclaManagers, ClaManagerInfoParams{
			Username: utils.GetBestUsername(&cclaSignature.SignatureACL[i]),
			Email:    getBestEmail(&cclaSignature.SignatureACL[i]),
		})
	}

	// Keep track of the company approvals as they will look after this update, so coverage
	// re-checks consider every removal (and addition) in the request, not just the current branch
	approvalList := ApprovalList{
		EmailApprovals:          effectiveApprovals(cclaSignature.EmailApprovalList, params.AddEmailApprovalList, params.RemoveEmailApprovalList),
		DomainApprovals:         effectiveApprovals(cclaSignature.DomainApprovalList, params.AddDomainApprovalList, params.RemoveDomainApprovalList),
		GitHubUsernameApprovals: effectiveApprovals(cclaSignature.GithubUsernameApprovalList, params.AddGithubUsernameApprovalList, params.RemoveGithubUsernameApprovalList),
		GitHubOrgApprovals:      effectiveApprovals(cclaSignature.GithubOrgApprovalList, params.AddGithubOrgApprovalList, params.RemoveGithubOrgApprovalList),
		GitlabUsernameApprovals: effectiveApprovals(cclaSignature.GitlabUsernameApprovalList, params.AddGitlabUsernameApprovalList, params.RemoveGitlabUsernameApprovalList),
		GitlabOrgApprovals:      effectiveApprovals(cclaSignature.GitlabOrgApprovalList, params.AddGitlabOrgApprovalList, params.RemoveGitlabOrgApprovalList),
		CLAManager:              claManager,
		ICLAs:                   make([]*models.IclaSignature, 0),
		ECLAs:                   make([]*models.Signature, 0),
		ManagersInfo:            cclaManagers,
		CCLASignature:           cclaSignature,
		ClaGroupID:              projectID,
		ClaGroupName:            claGroupModel.ProjectName,
		CompanyID:               companyID,
	}

	// GitLab group removal targets are resolved before any branch writes, so a lookup failure changes nothing
	var removedGroupMembers []string
	var removedGroupECLAs []*models.Signature
	if len(params.RemoveGitlabOrgApprovalList) > 0 {
		var targetsErr error
		removedGroupMembers, removedGroupECLAs, targetsErr = repo.gitLabOrgRemovalTargets(ctx, projectID, companyID, params.RemoveGitlabOrgApprovalList, approvalList.GitlabOrgApprovals)
		if targetsErr != nil {
			return nil, targetsErr
		}
	}

	expressionAttributeNames := map[string]*string{}
	expressionAttributeValues := map[string]*dynamodb.AttributeValue{}
	haveAdditions := false
	updateExpression := ""
	// the approvals table follows the signature write: at once for a removed column, else after the final update;
	// a caller that asked through deferApprovalTableUpdates runs these writes itself
	var approvalTableUpdates []func()
	runApprovalTableUpdates := func(updates ...func()) {
		if deferred, ok := ctx.Value(approvalTableUpdatesKey{}).(*[]func()); ok {
			*deferred = append(*deferred, updates...)
			return
		}
		for _, update := range updates {
			update()
		}
	}
	updateApprovalTableAfterWrite := func(attrList *dynamodb.AttributeValue, approvalList []string, criteria string, add bool) {
		companyName := cclaSignature.SignatureReferenceName
		update := func() {
			repo.updateApprovalTable(ctx, approvalList, criteria, signatureID, projectID, companyID, companyName, add)
		}
		if attrList == nil || attrList.L == nil {
			runApprovalTableUpdates(update)
			return
		}
		approvalTableUpdates = append(approvalTableUpdates, update)
	}

	employeeSignatureParams := signatures.GetProjectCompanyEmployeeSignaturesParams{
		ProjectID: projectID,
		CompanyID: companyID,
	}

	//authUser := auth.User{
	//	Email:    claManager.LfEmail.String(),
	//	UserName: claManager.LfUsername,
	//}

	// Keep track of gerrit users under a give CLA Group
	var gerritICLAECLAs []string

	// Only load the gerrit user information, which is costly, if we have updates to remove email or email domains
	if len(params.RemoveEmailApprovalList) > 0 || len(params.RemoveDomainApprovalList) > 0 {

		goRoutines := 0
		gerritResultChannel := make(chan *GerritUserResponse, goRoutines)
		gerritQueryStartTime, _ := utils.CurrentTime()
		//go repo.getGerritUsers(ctx, &authUser, projectID, utils.ClaTypeICLA, gerritResultChannel)
		//go repo.getGerritUsers(ctx, &authUser, projectID, utils.ClaTypeECLA, gerritResultChannel)

		log.WithFields(f).Debug("waiting on gerrit user query results from 2 go routines...")
		for i := 0; i < goRoutines; i++ {
			results := <-gerritResultChannel
			log.WithFields(f).Debugf("received gerrit user query results response for %s - took: %+v", results.queryType, time.Since(gerritQueryStartTime))
			if results.Error != nil {
				log.WithFields(f).WithError(results.Error).Warnf("problem retrieving gerrit users for %s, error: %+v", results.queryType, results.Error)
			} else {
				for _, member := range results.gerritGroupResponse.Members {
					gerritICLAECLAs = append(gerritICLAECLAs, member.Username)
				}
				log.WithFields(f).Debugf("updated gerrit user query results response for %s - list size is %d...", results.queryType, len(gerritICLAECLAs))
			}
		}
		log.WithFields(f).Debugf("received the gerrit user query results from %d go routines...", goRoutines)
	}

	// If we have an add or remove email list...we need to run an update for this column
	if len(params.AddEmailApprovalList) > 0 || len(params.RemoveEmailApprovalList) > 0 {
		columnName := SignatureEmailApprovalListColumn
		attrList := buildApprovalAttributeList(ctx, cclaSignature.EmailApprovalList, params.AddEmailApprovalList, params.RemoveEmailApprovalList)
		// If no entries after consolidating all the updates, we need to remove the column
		if attrList == nil || attrList.L == nil {
			var rmColErr error
			cclaSignature, rmColErr = repo.removeColumn(ctx, cclaSignature.SignatureID, columnName, lock)
			if rmColErr != nil {
				msg := fmt.Sprintf("unable to remove column %s for signature for company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t",
					columnName, companyID, projectID, true, true)
				log.WithFields(f).Warn(msg)
				return nil, errors.New(msg)
			}
		} else {
			haveAdditions = true
			expressionAttributeNames["#E"] = aws.String(columnName)
			expressionAttributeValues[":e"] = attrList
			updateExpression = updateExpression + " #E = :e, "
		}

		log.WithFields(f).Debugf("updating approval list table")

		if params.AddEmailApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.AddEmailApprovalList, utils.EmailApprovalCriteria, true)
		}

		// if email removal update signature approvals
		if params.RemoveEmailApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.RemoveEmailApprovalList, utils.EmailApprovalCriteria, false)
			log.WithFields(f).Debugf("removing email: %+v from the Approved List", params.RemoveEmailApprovalList)
			var wg sync.WaitGroup
			wg.Add(len(params.RemoveEmailApprovalList))
			approvalList.Criteria = utils.EmailCriteria
			approvalList.ApprovalList = params.RemoveEmailApprovalList
			approvalList.Action = utils.RemoveApprovals
			approvalList.Version = claGroupModel.Version
			for _, email := range params.RemoveEmailApprovalList {
				go func(email string) {
					defer wg.Done()
					email = strings.ToLower(strings.TrimSpace(email))
					// per-goroutine copy - the shared struct must not be mutated concurrently
					entryApprovalList := approvalList
					entryApprovalList.ICLAs = nil
					entryApprovalList.ECLAs = nil
					log.WithFields(f).Debugf("getting cla user record for email: %s ", email)
					userSearch, userErr := repo.usersRepo.SearchUsers("user_emails", email, false)
					if userErr != nil || userSearch == nil {
						log.WithFields(f).Debugf("error getting user by email: %s ", email)
						return
					}
					criteria := &ApprovalCriteria{
						UserEmail: email,
					}
					log.WithFields(f).Debugf("Updating signature records for email approval list: %+v ", params.RemoveEmailApprovalList)
					signs, appErr := repo.GetProjectCompanyEmployeeSignatures(ctx, employeeSignatureParams, criteria)
					if appErr != nil {
						log.WithFields(f).Debugf("unable to get Company Employee signatures : %+v ", appErr)
						return
					}

					if len(signs.Signatures) == 0 {
						log.WithFields(f).Debugf("company employee signatures do not exist for company: %s and project: %s ", companyID, projectID)
					}

					if len(signs.Signatures) > 0 {
						entryApprovalList.ECLAs = signs.Signatures
					}

					// older ECLA records may lack the user_email attribute the criteria query filters on,
					// so fall back to a per-user employee signature lookup for anyone the query missed
					for _, matchedUser := range userSearch.Users {
						if employeeSignatureListed(entryApprovalList.ECLAs, matchedUser.UserID) {
							continue
						}
						ecla, eclaErr := repo.getEmployeeSignatureByUserID(ctx, projectID, companyID, matchedUser.UserID)
						if eclaErr != nil {
							log.WithFields(f).Warnf("unable to lookup employee signature for user: %s : %v", matchedUser.UserID, eclaErr)
							continue
						}
						if ecla != nil {
							entryApprovalList.ECLAs = append(entryApprovalList.ECLAs, ecla)
						}
					}

					if len(userSearch.Users) > 0 {
						// Try and grab iclaSignature records for users
						results := make(chan *ICLAUserResponse, len(userSearch.Users))
						go func() {
							defer close(results)
							for _, user := range userSearch.Users {
								icla, iclaErr := repo.GetIndividualSignature(ctx, projectID, user.UserID, &approved, &signed)
								if iclaErr != nil || icla == nil {
									results <- &ICLAUserResponse{
										Error: fmt.Errorf("unable to get icla for user: %s ", user.UserID),
									}
								} else {

									// Update gerrit user
									//									if utils.StringInSlice(user.LfUsername, gerritICLAECLAs) {
									//										gerritIclaErr := repo.gerritService.RemoveUserFromGroup(ctx, &authUser, approvalList.ClaGroupID, user.LfUsername, utils.ClaTypeICLA)
									//										if gerritIclaErr != nil {
									//											msg := fmt.Sprintf("unable to remove gerrit user: %s from group: %s", user.LfUsername, approvalList.ClaGroupID)
									//											log.WithFields(f).WithError(gerritIclaErr).Warn(msg)
									//										}
									//										eclaErr := repo.gerritService.RemoveUserFromGroup(ctx, &authUser, approvalList.ClaGroupID, user.LfUsername, utils.ClaTypeECLA)
									//										if eclaErr != nil {
									//											msg := fmt.Sprintf("unable to remove gerrit user: %s from group: %s", user.LfUsername, approvalList.ClaGroupID)
									//											log.WithFields(f).WithError(eclaErr).Warn(msg)
									//										}
									//									}
									results <- &ICLAUserResponse{
										ICLASignature: &models.IclaSignature{
											GithubUsername: icla.UserGHUsername,
											LfUsername:     user.LfUsername,
											SignatureID:    icla.SignatureID,
										},
									}
								}
							}
						}()

						for result := range results {
							if result.Error == nil {
								log.WithFields(f).Debug("processing icla...")
								entryApprovalList.ICLAs = append(entryApprovalList.ICLAs, result.ICLASignature)
							}
						}

					}

					// Invalidate signatures
					invalidatedICLAs, invalidatedECLAs, recheckErr := repo.invalidateSignatures(ctx, &entryApprovalList, claManager, eventArgs)
					if recheckErr != nil {
						log.WithFields(f).WithError(recheckErr).Warn("some acknowledgment re-checks of this entry removal failed - the removal continues")
					}

					// Send email
					if len(invalidatedICLAs) > 0 || len(invalidatedECLAs) > 0 {
						repo.sendEmail(ctx, email, &entryApprovalList, invalidatedICLAs, invalidatedECLAs)
					}

				}(email)
			}
			wg.Wait()
		}
	}

	if len(params.AddDomainApprovalList) > 0 || len(params.RemoveDomainApprovalList) > 0 {

		columnName := SignatureDomainApprovalListColumn
		attrList := buildApprovalAttributeList(ctx, cclaSignature.DomainApprovalList, params.AddDomainApprovalList, params.RemoveDomainApprovalList)
		// If no entries after consolidating all the updates, we need to remove the column
		if attrList == nil || attrList.L == nil {
			var rmColErr error
			cclaSignature, rmColErr = repo.removeColumn(ctx, cclaSignature.SignatureID, columnName, lock)
			if rmColErr != nil {
				msg := fmt.Sprintf("unable to remove column %s for signature for company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t",
					columnName, companyID, projectID, true, true)
				log.WithFields(f).Warn(msg)
				return nil, errors.New(msg)
			}
		} else {
			haveAdditions = true
			expressionAttributeNames["#D"] = aws.String(columnName)
			expressionAttributeValues[":d"] = attrList
			updateExpression = updateExpression + " #D = :d, "
		}

		log.WithFields(f).Debugf("updating approval list table")
		if params.AddDomainApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.AddDomainApprovalList, utils.DomainApprovalCriteria, true)
		}

		if params.RemoveDomainApprovalList != nil {
			// Get ICLAs
			log.WithFields(f).Debug("getting icla records... ")
			iclas, iclaErr := repo.GetClaGroupICLASignatures(ctx, approvalList.ClaGroupID, nil, &approved, &signed, 0, "", true)
			if iclaErr != nil {
				log.WithFields(f).Warn("unable to get iclas")
			}
			// Get ECLAs
			log.WithFields(f).Debug("getting ecla records... ")
			companyProjectParams := signatures.GetProjectCompanyEmployeeSignaturesParams{
				CompanyID: approvalList.CompanyID,
				ProjectID: approvalList.ClaGroupID,
			}

			criteria := ApprovalCriteria{}
			eclas, eclaErr := repo.GetProjectCompanyEmployeeSignatures(ctx, companyProjectParams, &criteria)
			if eclaErr != nil {
				log.WithFields(f).Warnf("unable to get cclas for company: %s and project: %s ", approvalList.CompanyID, approvalList.ClaGroupID)
			}

			approvalList.Criteria = utils.EmailDomainCriteria
			approvalList.ApprovalList = params.RemoveDomainApprovalList
			approvalList.Action = utils.RemoveApprovals
			approvalList.GerritICLAECLAs = gerritICLAECLAs
			approvalList.ClaGroupID = projectID
			approvalList.ClaGroupName = claGroupModel.ProjectName
			approvalList.CompanyID = companyID
			approvalList.Version = claGroupModel.Version
			if iclas != nil {
				approvalList.ICLAs = iclas.List
			}
			if eclas != nil {
				approvalList.ECLAs = eclas.Signatures
			}

			if _, _, recheckErr := repo.invalidateSignatures(ctx, &approvalList, claManager, eventArgs); recheckErr != nil {
				log.WithFields(f).WithError(recheckErr).Warn("some acknowledgment re-checks of the domain removal failed - the removal continues")
			}
			updateApprovalTableAfterWrite(attrList, params.RemoveDomainApprovalList, utils.DomainApprovalCriteria, false)
		}
	}

	if len(params.AddGithubUsernameApprovalList) > 0 || len(params.RemoveGithubUsernameApprovalList) > 0 {
		columnName := SignatureGitHubUsernameApprovalListColumn
		attrList := buildApprovalAttributeList(ctx, cclaSignature.GithubUsernameApprovalList, params.AddGithubUsernameApprovalList, params.RemoveGithubUsernameApprovalList)
		// If no entries after consolidating all the updates, we need to remove the column
		if attrList == nil || attrList.L == nil {
			var rmColErr error
			cclaSignature, rmColErr = repo.removeColumn(ctx, cclaSignature.SignatureID, columnName, lock)
			if rmColErr != nil {
				msg := fmt.Sprintf("unable to remove column %s for signature for company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t",
					columnName, companyID, projectID, true, true)
				log.WithFields(f).Warn(msg)
				return nil, errors.New(msg)
			}
		} else {
			haveAdditions = true
			expressionAttributeNames["#GHU"] = aws.String(columnName)
			expressionAttributeValues[":ghu"] = attrList
			updateExpression = updateExpression + " #GHU = :ghu, "
		}

		if params.AddGithubUsernameApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.AddGithubUsernameApprovalList, utils.GithubUsernameApprovalCriteria, true)
		}
		if params.RemoveGithubUsernameApprovalList != nil {

			updateApprovalTableAfterWrite(attrList, params.RemoveGithubUsernameApprovalList, utils.GithubUsernameApprovalCriteria, false)
			// if email removal update signature approvals
			if params.RemoveGithubUsernameApprovalList != nil {
				var wg sync.WaitGroup
				approvalList.Criteria = utils.GitHubUsernameCriteria
				approvalList.ApprovalList = params.RemoveGithubUsernameApprovalList
				approvalList.Action = utils.RemoveApprovals
				approvalList.ClaGroupID = projectID
				approvalList.ClaGroupName = claGroupModel.ProjectName
				approvalList.CompanyID = companyID
				approvalList.Version = claGroupModel.Version
				wg.Add(len(params.RemoveGithubUsernameApprovalList))
				for _, ghUsername := range params.RemoveGithubUsernameApprovalList {
					go func(ghUsername string) {
						defer wg.Done()
						// per-goroutine copy - the shared struct must not be mutated concurrently
						entryApprovalList := approvalList
						entryApprovalList.ICLAs = nil
						entryApprovalList.ECLAs = nil

						criteria := &ApprovalCriteria{
							GitHubUsername: ghUsername,
						}
						log.WithFields(f).Debugf("Updating signature records for github username apporval list: %+v ", params.RemoveGithubUsernameApprovalList)
						signs, ghUserErr := repo.GetProjectCompanyEmployeeSignatures(ctx, employeeSignatureParams, criteria)
						if ghUserErr != nil {
							log.WithFields(f).Debugf("unable to get Company Employee signatures : %+v ", ghUserErr)
							return
						}
						if signs.Signatures != nil {
							entryApprovalList.ECLAs = signs.Signatures
						}
						// Get ICLAs
						claUser, claErr := repo.usersRepo.GetUserByGitHubUsername(ghUsername)
						if claErr != nil {
							log.WithFields(f).Debugf("unable to get user by github username: %s ", ghUsername)
							return
						}
						if claUser != nil {
							// older ECLA records may lack the user_github_username attribute the criteria
							// query filters on, so fall back to a per-user employee signature lookup
							if !employeeSignatureListed(entryApprovalList.ECLAs, claUser.UserID) {
								ecla, eclaErr := repo.getEmployeeSignatureByUserID(ctx, projectID, companyID, claUser.UserID)
								if eclaErr != nil {
									log.WithFields(f).Warnf("unable to lookup employee signature for user: %s : %v", claUser.UserID, eclaErr)
								} else if ecla != nil {
									entryApprovalList.ECLAs = append(entryApprovalList.ECLAs, ecla)
								}
							}
							icla, iclaErr := repo.GetIndividualSignature(ctx, projectID, claUser.UserID, &approved, &signed)
							if iclaErr != nil || icla == nil {
								log.WithFields(f).Debugf("unable to get icla signature for user with github username: %s ", ghUsername)
							}
							if icla != nil {
								// Convert to IclSignature instance to leverage invalidateSignatures helper function
								entryApprovalList.ICLAs = []*models.IclaSignature{{
									GithubUsername: icla.UserGHUsername,
									LfUsername:     icla.UserLFID,
									SignatureID:    icla.SignatureID,
								}}
							}
						}

						invalidatedICLAs, invalidatedECLAs, recheckErr := repo.invalidateSignatures(ctx, &entryApprovalList, claManager, eventArgs)
						if recheckErr != nil {
							log.WithFields(f).WithError(recheckErr).Warn("some acknowledgment re-checks of this entry removal failed - the removal continues")
						}

						// Send Email
						if len(invalidatedICLAs) > 0 || len(invalidatedECLAs) > 0 {
							if recipient := getBestEmail(claUser); recipient != "" {
								repo.sendEmail(ctx, recipient, &entryApprovalList, invalidatedICLAs, invalidatedECLAs)
							} else {
								log.WithFields(f).Warnf("no usable email for invalidated user - skipping notification")
							}
						}

					}(ghUsername)
				}
				wg.Wait()
			}
		}
	}

	if len(params.AddGithubOrgApprovalList) > 0 || len(params.RemoveGithubOrgApprovalList) > 0 {
		columnName := SignatureGitHubOrgApprovalListColumn

		// everything the removal depends on is resolved before this branch writes anything:
		// removing the last organization drops the column right away, and a lookup failing
		// afterwards would leave the criterion gone with every member still approved.
		// An add-only request (no removal list, or an explicitly empty one) resolves nothing.
		var removedOrgMembers []string
		var removedOrgECLAs []*models.Signature
		if len(params.RemoveGithubOrgApprovalList) > 0 {
			var targetsErr error
			removedOrgMembers, removedOrgECLAs, targetsErr = repo.gitHubOrgRemovalTargets(ctx, projectID, companyID, params.RemoveGithubOrgApprovalList)
			if targetsErr != nil {
				return nil, targetsErr
			}
		}

		// the removed organizations' members are re-checked before the criterion changes, so a failed
		// re-check leaves the organization listed
		if len(params.RemoveGithubOrgApprovalList) > 0 {
			approvalList.Criteria = utils.GitHubOrgCriteria
			approvalList.ApprovalList = params.RemoveGithubOrgApprovalList
			approvalList.Action = utils.RemoveApprovals
			approvalList.Version = claGroupModel.Version
			approvalList.GitHubUsernames = removedOrgMembers
			// ICLAs carry no company link, so an organization removal never considers them
			approvalList.ICLAs = nil
			approvalList.ECLAs = removedOrgECLAs

			if _, _, recheckErr := repo.invalidateSignatures(ctx, &approvalList, claManager, eventArgs); recheckErr != nil {
				log.WithFields(f).WithError(recheckErr).Warnf("GitHub organization removal not committed for company ID: %s project ID: %s", companyID, projectID)
				return nil, fmt.Errorf("GitHub organization removal not committed for company ID: %s project ID: %s - %w", companyID, projectID, recheckErr)
			}
		}

		attrList := buildApprovalAttributeList(ctx, cclaSignature.GithubOrgApprovalList, params.AddGithubOrgApprovalList, params.RemoveGithubOrgApprovalList)
		// If no entries after consolidating all the updates, we need to remove the column
		if attrList == nil || attrList.L == nil {
			var rmColErr error
			cclaSignature, rmColErr = repo.removeColumn(ctx, cclaSignature.SignatureID, columnName, lock)
			if rmColErr != nil {
				msg := fmt.Sprintf("unable to remove column %s for signature for company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t",
					columnName, companyID, projectID, true, true)
				log.WithFields(f).Warn(msg)
				return nil, errors.New(msg)
			}
		} else {
			haveAdditions = true
			expressionAttributeNames["#GHO"] = aws.String(columnName)
			expressionAttributeValues[":gho"] = attrList
			updateExpression = updateExpression + " #GHO = :gho, "
		}

		if params.AddGithubOrgApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.AddGithubOrgApprovalList, utils.GithubOrgApprovalCriteria, true)
		}

		if len(params.RemoveGithubOrgApprovalList) > 0 {
			updateApprovalTableAfterWrite(attrList, params.RemoveGithubOrgApprovalList, utils.GithubOrgApprovalCriteria, false)
		}
	}

	if len(params.AddGitlabUsernameApprovalList) > 0 || len(params.RemoveGitlabUsernameApprovalList) > 0 {
		columnName := SignatureGitlabUsernameApprovalListColumn
		attrList := buildApprovalAttributeList(ctx, cclaSignature.GitlabUsernameApprovalList, params.AddGitlabUsernameApprovalList, params.RemoveGitlabUsernameApprovalList)
		// If no entries after consolidating all the updates, we need to remove the column
		if attrList == nil || attrList.L == nil {
			var rmColErr error
			cclaSignature, rmColErr = repo.removeColumn(ctx, cclaSignature.SignatureID, columnName, lock)
			if rmColErr != nil {
				msg := fmt.Sprintf("unable to remove column %s for signature for company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t",
					columnName, companyID, projectID, true, true)
				log.WithFields(f).Warn(msg)
				return nil, errors.New(msg)
			}
		} else {
			haveAdditions = true
			expressionAttributeNames["#GLU"] = aws.String(columnName)
			expressionAttributeValues[":glu"] = attrList
			updateExpression = updateExpression + " #GLU = :glu, "
		}
		if params.AddGitlabUsernameApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.AddGitlabUsernameApprovalList, utils.GitlabUsernameApprovalCriteria, true)
		}
		if params.RemoveGitlabUsernameApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.RemoveGitlabUsernameApprovalList, utils.GitlabUsernameApprovalCriteria, false)
			// if email removal update signature approvals
			if params.RemoveGitlabUsernameApprovalList != nil {
				approvalList.Criteria = utils.GitlabUsernameCriteria
				approvalList.ApprovalList = params.RemoveGitlabUsernameApprovalList
				approvalList.Action = utils.RemoveApprovals
				approvalList.ClaGroupID = projectID
				approvalList.ClaGroupName = claGroupModel.ProjectName
				approvalList.CompanyID = companyID
				approvalList.Version = claGroupModel.Version

				// Get ICLAs
				var wg sync.WaitGroup
				wg.Add(len(params.RemoveGitlabUsernameApprovalList))
				for _, ghUsername := range params.RemoveGitlabUsernameApprovalList {
					go func(gitLabUsername string) {
						defer wg.Done()
						// per-goroutine copy - the shared struct must not be mutated concurrently
						entryApprovalList := approvalList
						entryApprovalList.ICLAs = nil
						entryApprovalList.ECLAs = nil

						criteria := &ApprovalCriteria{
							GitlabUsername: gitLabUsername,
						}
						log.WithFields(f).Debugf("Updating signature records for gitlab username apporval list: %+v ", params.RemoveGitlabUsernameApprovalList)
						signs, ghUserErr := repo.GetProjectCompanyEmployeeSignatures(ctx, employeeSignatureParams, criteria)
						if ghUserErr != nil {
							log.WithFields(f).Debugf("unable to get Company Employee signatures : %+v ", ghUserErr)
							return
						}
						if signs.Signatures != nil {
							entryApprovalList.ECLAs = signs.Signatures
						}

						claUser, claErr := repo.usersRepo.GetUserByGitLabUsername(gitLabUsername)
						if claErr != nil {
							log.WithFields(f).Debugf("unable to get User by gitlab username: %s ", gitLabUsername)
							return
						}
						if claUser != nil {
							// older ECLA records may lack the user_gitlab_username attribute the criteria
							// query filters on, so fall back to a per-user employee signature lookup
							if !employeeSignatureListed(entryApprovalList.ECLAs, claUser.UserID) {
								ecla, eclaErr := repo.getEmployeeSignatureByUserID(ctx, projectID, companyID, claUser.UserID)
								if eclaErr != nil {
									log.WithFields(f).Warnf("unable to lookup employee signature for user: %s : %v", claUser.UserID, eclaErr)
								} else if ecla != nil {
									entryApprovalList.ECLAs = append(entryApprovalList.ECLAs, ecla)
								}
							}
							icla, iclaErr := repo.GetIndividualSignature(ctx, projectID, claUser.UserID, &approved, &signed)
							if iclaErr != nil || icla == nil {
								log.WithFields(f).Debugf("unable to get icla signature for user with gitlab username: %s ", gitLabUsername)
							}
							if icla != nil {
								// Convert to IclSignature instance to leverage invalidateSignatures helper function
								entryApprovalList.ICLAs = []*models.IclaSignature{{
									GitlabUsername: icla.UserGitlabUsername,
									LfUsername:     icla.UserLFID,
									SignatureID:    icla.SignatureID,
								}}
							}
						}

						invalidatedICLAs, invalidatedECLAs, recheckErr := repo.invalidateSignatures(ctx, &entryApprovalList, claManager, eventArgs)
						if recheckErr != nil {
							log.WithFields(f).WithError(recheckErr).Warn("some acknowledgment re-checks of this entry removal failed - the removal continues")
						}

						// Send Email
						if len(invalidatedICLAs) > 0 || len(invalidatedECLAs) > 0 {
							if recipient := getBestEmail(claUser); recipient != "" {
								repo.sendEmail(ctx, recipient, &entryApprovalList, invalidatedICLAs, invalidatedECLAs)
							} else {
								log.WithFields(f).Warnf("no usable email for invalidated user - skipping notification")
							}
						}

					}(ghUsername)
				}
				wg.Wait()
			}
		}
	}

	if len(params.AddGitlabOrgApprovalList) > 0 || len(params.RemoveGitlabOrgApprovalList) > 0 {
		columnName := SignatureGitlabOrgApprovalListColumn

		// the removed groups' members are re-checked before the criterion changes (see the GitHub branch)
		if len(params.RemoveGitlabOrgApprovalList) > 0 {
			approvalList.Criteria = utils.GitlabOrgCriteria
			approvalList.ApprovalList = params.RemoveGitlabOrgApprovalList
			approvalList.Action = utils.RemoveApprovals
			approvalList.Version = claGroupModel.Version
			approvalList.GitlabUsernames = removedGroupMembers
			// ICLAs carry no company link, so a group removal never considers them
			approvalList.ICLAs = nil
			approvalList.ECLAs = removedGroupECLAs

			if _, _, recheckErr := repo.invalidateSignatures(ctx, &approvalList, claManager, eventArgs); recheckErr != nil {
				log.WithFields(f).WithError(recheckErr).Warnf("GitLab group removal not committed for company ID: %s project ID: %s", companyID, projectID)
				return nil, fmt.Errorf("GitLab group removal not committed for company ID: %s project ID: %s - %w", companyID, projectID, recheckErr)
			}
		}

		attrList := buildApprovalAttributeList(ctx, cclaSignature.GitlabOrgApprovalList, params.AddGitlabOrgApprovalList, params.RemoveGitlabOrgApprovalList)
		// If no entries after consolidating all the updates, we need to remove the column
		if attrList == nil || attrList.L == nil {
			var rmColErr error
			cclaSignature, rmColErr = repo.removeColumn(ctx, cclaSignature.SignatureID, columnName, lock)
			if rmColErr != nil {
				msg := fmt.Sprintf("unable to remove column %s for signature for company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t",
					columnName, companyID, projectID, true, true)
				log.WithFields(f).Warn(msg)
				return nil, errors.New(msg)
			}
		} else {
			haveAdditions = true
			expressionAttributeNames["#GLO"] = aws.String(columnName)
			expressionAttributeValues[":glo"] = attrList
			updateExpression = updateExpression + " #GLO = :glo, "
		}

		if params.AddGitlabOrgApprovalList != nil {
			updateApprovalTableAfterWrite(attrList, params.AddGitlabOrgApprovalList, utils.GitlabOrgApprovalCriteria, true)
		}

		if len(params.RemoveGitlabOrgApprovalList) > 0 {
			updateApprovalTableAfterWrite(attrList, params.RemoveGitlabOrgApprovalList, utils.GitlabOrgApprovalCriteria, false)
		}
	}
	// Ensure at least one value is set for us to update
	if !haveAdditions {
		log.WithFields(f).Debugf("no updates required to any of the approved list values company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t - expecting at least something to update",
			companyID, projectID, true, true)
		return cclaSignature, nil
	}

	// Remove trailing comma from the expression, if present
	updateExpression = utils.TrimRemoveTrailingComma("SET " + updateExpression)

	// Update dynamoDB table
	input := &dynamodb.UpdateItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(cclaSignature.SignatureID),
			},
		},
		ExpressionAttributeNames:  expressionAttributeNames,
		ExpressionAttributeValues: expressionAttributeValues,
		UpdateExpression:          aws.String(updateExpression),
	}
	holdApprovalListLock(input, lock)

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("error updating approval lists for company ID: %s project ID: %s, type: ccla, signed: %t, approved: %t, error: %v",
			companyID, projectID, signed, approved, updateErr)
		return nil, approvalListLockLost(updateErr)
	}

	runApprovalTableUpdates(approvalTableUpdates...)

	// Query the CCLA signature once again to load the most recent updates which include approval list updates from above
	updatedSig, err := repo.GetCorporateSignature(ctx, projectID, companyID, &approved, &signed)
	if err != nil || cclaSignature == nil {
		msg := fmt.Sprintf("unable to get corporate signature for CLA Group: %s and company: %s", projectID, companyID)
		log.WithFields(f).Warn(msg)
		return nil, errors.New(msg)
	}

	// Just grab and use the first one - need to figure out conflict resolution if more than one
	return updatedSig, nil
}

// approvalListLockColumn holds, while an approval list update of the CCLA runs, the time its lock expires
const approvalListLockColumn = "approval_list_lock"

// the lock outlives the 300 s the v4 API lambda may run, so only the lock of a dead update is taken over
var (
	approvalListLockTTL  = 330 * time.Second
	approvalListLockWait = 20 * time.Second
	approvalListLockPoll = 200 * time.Millisecond
)

// ErrApprovalListLocked is returned when another update of the same approval lists did not finish in time
var ErrApprovalListLocked = errors.New("another update of this approval list is still running - please try again")

var errApprovalListNoSignature = errors.New("not found")

// ErrApprovalListLockLost is returned when an update lost its lock before it wrote the lists
var ErrApprovalListLockLost = errors.New("this approval list update took too long and another one replaced it - please try again")

// holdApprovalListLock makes a write of the approval lists apply only while lock is still the lock of the row
func holdApprovalListLock(input *dynamodb.UpdateItemInput, lock string) {
	input.ExpressionAttributeNames["#LOCK"] = aws.String(approvalListLockColumn)
	if input.ExpressionAttributeValues == nil {
		input.ExpressionAttributeValues = map[string]*dynamodb.AttributeValue{}
	}
	input.ExpressionAttributeValues[":lock"] = &dynamodb.AttributeValue{S: aws.String(lock)}
	input.ConditionExpression = aws.String("#LOCK = :lock")
}

func approvalListLockLost(err error) error {
	if aerr, ok := err.(awserr.Error); ok && aerr.Code() == dynamodb.ErrCodeConditionalCheckFailedException {
		return ErrApprovalListLockLost
	}
	return err
}

// lockApprovalList lets one approval list update of a CCLA run at a time: an update writes whole lists computed from what
// it read, so of two that overlap one is lost (easycla#5363). A lock that was never released expires on its own.
func (repo repository) lockApprovalList(ctx context.Context, signatureID string) (string, func(), error) {
	key := map[string]*dynamodb.AttributeValue{"signature_id": {S: aws.String(signatureID)}}
	names := map[string]*string{"#ID": aws.String("signature_id"), "#L": aws.String(approvalListLockColumn)}
	deadline := time.Now().Add(approvalListLockWait)
	expired := ""
	for {
		mine := strconv.FormatInt(time.Now().Add(approvalListLockTTL).UnixNano(), 10)
		condition := "attribute_exists(#ID) AND attribute_not_exists(#L)"
		values := map[string]*dynamodb.AttributeValue{":mine": {S: aws.String(mine)}}
		if expired != "" {
			condition = "attribute_exists(#ID) AND #L = :expired"
			values[":expired"] = &dynamodb.AttributeValue{S: aws.String(expired)}
		}
		_, lockErr := repo.dynamoDBClient.UpdateItemWithContext(ctx, &dynamodb.UpdateItemInput{
			TableName:                 aws.String(repo.signatureTableName),
			Key:                       key,
			ExpressionAttributeNames:  names,
			ExpressionAttributeValues: values,
			UpdateExpression:          aws.String("SET #L = :mine"),
			ConditionExpression:       aws.String(condition),
		})
		if lockErr == nil {
			return mine, func() { repo.unlockApprovalList(signatureID, mine) }, nil
		}
		if aerr, ok := lockErr.(awserr.Error); !ok || aerr.Code() != dynamodb.ErrCodeConditionalCheckFailedException {
			return "", nil, lockErr
		}
		held, getErr := repo.dynamoDBClient.GetItemWithContext(ctx, &dynamodb.GetItemInput{
			TableName:                aws.String(repo.signatureTableName),
			Key:                      key,
			ExpressionAttributeNames: names,
			ProjectionExpression:     aws.String("#ID, #L"),
			ConsistentRead:           aws.Bool(true),
		})
		if getErr != nil {
			return "", nil, getErr
		}
		if len(held.Item) == 0 {
			return "", nil, fmt.Errorf("signature %s: %w", signatureID, errApprovalListNoSignature)
		}
		expired = ""
		if lock := held.Item[approvalListLockColumn]; lock != nil {
			if until, parseErr := strconv.ParseInt(aws.StringValue(lock.S), 10, 64); parseErr != nil || until < time.Now().UnixNano() {
				expired = aws.StringValue(lock.S)
			}
		}
		if time.Now().After(deadline) {
			return "", nil, ErrApprovalListLocked
		}
		if expired != "" {
			continue
		}
		select {
		case <-ctx.Done():
			return "", nil, ctx.Err()
		case <-time.After(approvalListLockPoll):
		}
	}
}

// lockGitHubOrgApprovalList takes the approval list lock for a change of the GitHub organization list alone; a signature
// that does not exist is left to the caller's own checks
func (repo repository) lockGitHubOrgApprovalList(ctx context.Context, signatureID string) (func(), error) {
	_, unlock, err := repo.lockApprovalList(ctx, signatureID)
	if errors.Is(err, errApprovalListNoSignature) {
		return func() {}, nil
	}
	return unlock, err
}

func (repo repository) unlockApprovalList(signatureID, mine string) {
	_, err := repo.dynamoDBClient.UpdateItem(&dynamodb.UpdateItemInput{
		TableName:                 aws.String(repo.signatureTableName),
		Key:                       map[string]*dynamodb.AttributeValue{"signature_id": {S: aws.String(signatureID)}},
		ExpressionAttributeNames:  map[string]*string{"#L": aws.String(approvalListLockColumn)},
		ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{":mine": {S: aws.String(mine)}},
		UpdateExpression:          aws.String("REMOVE #L"),
		ConditionExpression:       aws.String("#L = :mine"),
	})
	if err != nil {
		log.WithField("signatureID", signatureID).WithError(err).Warn("unable to release the approval list lock - it expires on its own")
	}
}

// loadStoredApprovalLists replaces the approval lists of sig with a strongly consistent read of its row
func (repo repository) loadStoredApprovalLists(ctx context.Context, sig *models.Signature) error {
	stored, err := repo.GetItemSignatureConsistent(ctx, sig.SignatureID)
	if err != nil {
		return err
	}
	if stored == nil {
		return fmt.Errorf("signature %s not found", sig.SignatureID)
	}
	sig.EmailApprovalList = utils.GetNilSliceIfEmpty(stored.EmailApprovalList)
	sig.DomainApprovalList = utils.GetNilSliceIfEmpty(stored.EmailDomainApprovalList)
	sig.GithubUsernameApprovalList = utils.GetNilSliceIfEmpty(stored.GitHubUsernameApprovalList)
	sig.GithubOrgApprovalList = utils.GetNilSliceIfEmpty(stored.GitHubOrgApprovalList)
	sig.GitlabUsernameApprovalList = utils.GetNilSliceIfEmpty(stored.GitlabUsernameApprovalList)
	sig.GitlabOrgApprovalList = utils.GetNilSliceIfEmpty(stored.GitlabOrgApprovalList)
	return nil
}

type approvalTableUpdatesKey struct{}

// deferApprovalTableUpdates makes UpdateApprovalList leave its approvals table writes to the returned function.
func deferApprovalTableUpdates(ctx context.Context) (context.Context, func()) {
	var updates []func()
	return context.WithValue(ctx, approvalTableUpdatesKey{}, &updates), func() {
		for _, update := range updates {
			update()
		}
	}
}

func (repo *repository) updateApprovalTable(ctx context.Context, approvalList []string, criteria, signatureID, projectID, companyID, companyName string, add bool) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.addApprovalList",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}

	for _, item := range approvalList {
		log.WithFields(f).Debugf("adding approval request for item: %s with criteria: %s", item, criteria)
		approvalID, err := uuid.NewV4()
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to generate UUID for email: %s", item)
			continue
		}
		_, currentTime := utils.CurrentTime()

		// Check if it exists
		approvalItems, apprErr := repo.approvalRepo.SearchApprovalList(criteria, item, projectID, companyID, signatureID)
		if apprErr != nil {
			log.WithFields(f).WithError(apprErr).Warnf("unable to search approval list for item: %s", item)
			continue
		}

		if len(approvalItems) > 0 {
			// Update the existing record
			approvalItem := approvalItems[0]
			if add {
				log.WithFields(f).Debugf("approval request for item: %s with criteria: %s already exists", item, criteria)
				approvalItem.DateModified = currentTime
				approvalItem.DateAdded = currentTime
				approvalItem.Active = true
			} else {
				log.WithFields(f).Debugf("approval request for item: %s with criteria: %s already exists", item, criteria)
				approvalItem.DateModified = currentTime
				approvalItem.DateRemoved = currentTime
				approvalItem.Active = false
			}
			err = repo.approvalRepo.UpdateApprovalItem(approvalItem)

			if err != nil {
				log.WithFields(f).WithError(err).Warnf("unable to update approval request for item: %s", item)
				continue
			}
			log.WithFields(f).Debugf("updated approval request for item: %s with criteria: %s", item, criteria)
			continue
		}

		// create a new record
		approvalItem := approvals.ApprovalItem{
			ApprovalID:          approvalID.String(),
			SignatureID:         signatureID,
			ApprovalName:        item,
			ProjectID:           projectID,
			CompanyID:           companyID,
			ApprovalCriteria:    criteria,
			DateCreated:         currentTime,
			DateModified:        currentTime,
			ApprovalCompanyName: companyName,
		}

		if add {
			approvalItem.Active = true
			approvalItem.DateAdded = currentTime
			approvalItem.Note = "Auto-Added"
		} else {
			approvalItem.Active = false
			approvalItem.DateRemoved = currentTime
			approvalItem.Note = "Auto-Removed"
		}

		err = repo.approvalRepo.AddApprovalList(approvalItem)
		if err != nil {
			log.WithFields(f).WithError(err).Warnf("unable to add approval request for item: %s", item)
			continue
		}
		log.WithFields(f).Debugf("added approval request for item: %s with criteria: %s", item, criteria)
	}
}

// sendEmail is a helper function used to render email for (CCLA, ICLA, ECLA cases)
func (repo repository) sendEmail(ctx context.Context, email string, approvalList *ApprovalList, iclas []*models.IclaSignature, eclas []*models.Signature) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.sendEmail",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}
	companyName := ""
	company, companyErr := repo.companyRepo.GetCompany(ctx, approvalList.CompanyID)
	if companyErr != nil {
		log.WithFields(f).Debugf("unable to get company")
	}
	if company != nil {
		companyName = company.CompanyName
	}

	params := InvalidateSignatureTemplateParams{
		Company:       companyName,
		RecipientName: email,
		ClaManager:    utils.GetBestUsername(approvalList.CLAManager),
		CLAManagers:   approvalList.ManagersInfo,
		CLAGroupName:  approvalList.ClaGroupName,
	}

	// check for signature type (CCLA, ICLA, ECLA)
	var removalType = ""

	// case 1 CCLA
	if len(iclas) == 0 && len(eclas) == 0 {
		removalType = CCLA
	} else if len(iclas) > 0 && len(eclas) == 0 {
		// case 2 ccla + icla
		removalType = CCLAICLA
	} else if len(iclas) > 0 && len(eclas) > 0 {
		// case 3 ccla + icla + ecla
		removalType = CCLAICLAECLA
	} else if len(iclas) == 0 && len(eclas) > 0 {
		// case 4 ccla + ecla
		removalType = CCLAECLA
	}

	// Send CCLA Email
	if removalType == CCLA {
		subject := fmt.Sprintf("EasyCLA: CCLA invalidated  for :%s ", approvalList.ClaGroupName)
		log.WithFields(f).Debugf("sending ccla invalidation email to :%s ", email)
		body, renderErr := utils.RenderTemplate(approvalList.Version, InvalidateCCLASignatureTemplateName, InvalidateCCLASignatureTemplate, params)
		if renderErr != nil {
			log.WithFields(f).Debugf("unable to render email approval template for user: %s ", email)
		} else {
			err := utils.SendEmail(subject, body, []string{email})
			if err != nil {
				log.WithFields(f).Debugf("unable to send approval list update email to : %s ", email)
			}
		}
	} else if removalType == ICLA {
		subject := fmt.Sprintf("EasyCLA: ICLA invalidated  for :%s ", approvalList.ClaGroupName)
		log.WithFields(f).Debugf("sending icla invalidation email to :%s ", email)
		body, renderErr := utils.RenderTemplate(approvalList.Version, InvalidateICLASignatureTemplateName, InvalidateICLASignatureTemplate, params)
		if renderErr != nil {
			log.WithFields(f).Debugf("unable to render email approval template for user: %s ", email)
		} else {
			err := utils.SendEmail(subject, body, []string{email})
			if err != nil {
				log.WithFields(f).Debugf("unable to send approval list update email to : %s ", email)
			}
		}
	} else if removalType == CCLAICLA {
		subject := fmt.Sprintf("EasyCLA: ICLA invalidated  for :%s ", approvalList.ClaGroupName)
		log.WithFields(f).Debugf("sending icla invalidation email to :%s ", email)
		body, renderErr := utils.RenderTemplate(approvalList.Version, InvalidateCCLAICLASignatureTemplateName, InvalidateCCLASignatureTemplate, params)
		if renderErr != nil {
			log.WithFields(f).Debugf("unable to render email approval template for user: %s ", email)
		} else {
			err := utils.SendEmail(subject, body, []string{email})
			if err != nil {
				log.WithFields(f).Debugf("unable to send approval list update email to : %s ", email)
			}
		}
	} else if removalType == CCLAECLA {
		subject := fmt.Sprintf("EasyCLA: Employee Acknowledgment invalidated for %s", approvalList.ClaGroupName)
		log.WithFields(f).Debugf("sending employee acknowledgment invalidation email to :%s ", email)
		body, renderErr := utils.RenderTemplate(approvalList.Version, InvalidateCCLAECLASignatureTemplateName, InvalidateCCLAECLASignatureTemplate, params)
		if renderErr != nil {
			log.WithFields(f).Debugf("unable to render email approval template for user: %s ", email)
		} else {
			err := utils.SendEmail(subject, body, []string{email})
			if err != nil {
				log.WithFields(f).Debugf("unable to send approval list update email to : %s ", email)
			}
		}
	} else if removalType == CCLAICLAECLA {
		subject := fmt.Sprintf("EasyCLA: Employee Acknowledgment invalidated for %s", approvalList.ClaGroupName)
		log.WithFields(f).Debugf("sending employee acknowledgment invalidation email to :%s ", email)
		body, renderErr := utils.RenderTemplate(approvalList.Version, InvalidateCCLAICLAECLASignatureTemplateName, InvalidateCCLAICLAECLASignatureTemplate, params)
		if renderErr != nil {
			log.WithFields(f).Debugf("unable to render email approval template for user: %s ", email)
		} else {
			err := utils.SendEmail(subject, body, []string{email})
			if err != nil {
				log.WithFields(f).Debugf("unable to send approval list update email to : %s ", email)
			}
		}
	}
}

// invalidateICLAsOnApprovalListRemoval gates the historic behavior of also invalidating a
// contributor's ICLA when they are removed from a CCLA approved list. ICLAs are personal and
// have no company link, so a corporate approved list edit must not touch them (#5166).
const invalidateICLAsOnApprovalListRemoval = false

// nilSignatureEntry labels a nil signature slice entry in the panic-recovery logs
const nilSignatureEntry = "<nil entry>"

// employeeSignatureListed reports whether the given user already has an employee signature in the list
func employeeSignatureListed(eclas []*models.Signature, userID string) bool {
	for _, ecla := range eclas {
		if ecla.SignatureReferenceID == userID {
			return true
		}
	}
	return false
}

// getEmployeeSignatureByUserID looks up the active employee acknowledgment (ECLA) for the given
// user, project and company by user ID alone - no filtering on the user_email/user_github_username
// signature attributes, which older ECLA records may lack
func (repo repository) getEmployeeSignatureByUserID(ctx context.Context, projectID, companyID, userID string) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.getEmployeeSignatureByUserID",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"projectID":      projectID,
		"companyID":      companyID,
		"userID":         userID,
	}

	condition := expression.Key("signature_project_id").Equal(expression.Value(projectID)).
		And(expression.Key("signature_reference_id").Equal(expression.Value(userID)))
	var filterAdded bool
	var filter expression.ConditionBuilder
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").Equal(expression.Value(companyID)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)

	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithFilter(filter).WithProjection(buildProjection()).Build()
	if err != nil {
		return nil, err
	}
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		FilterExpression:          expr.Filter(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(SignatureProjectReferenceIndex),
		Limit:                     aws.Int64(100),
	}

	sigs := make([]*models.Signature, 0)
	var lastEvaluatedKey string
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			return nil, errQuery
		}
		signatureList, modelErr := repo.buildProjectSignatureModels(ctx, results, projectID, LoadACLDetails)
		if modelErr != nil {
			return nil, modelErr
		}
		sigs = append(sigs, signatureList...)
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}
	}

	if len(sigs) == 0 {
		return nil, nil
	}
	if len(sigs) > 1 {
		log.WithFields(f).Warnf("found multiple matching employee signatures - found %d total", len(sigs))
	}
	return sigs[0], nil
}

// invalidateSignatures is a helper function that invalidates signature records based on approval list.
// It returns the signatures that were actually invalidated.
func (repo repository) invalidateSignatures(ctx context.Context, approvalList *ApprovalList, claManager *models.User, eventArgs *events.LogEventArgs) ([]*models.IclaSignature, []*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.invalidateSignatures",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"claGroupID":     approvalList.ClaGroupID,
	}

	var invalidatedMutex sync.Mutex
	var invalidatedICLAs []*models.IclaSignature
	var invalidatedECLAs []*models.Signature
	// the first re-check failure and how many there were, so the caller can refuse to commit a removal
	var firstFailure error
	failures := 0
	recheckFailed := func(signatureID string, cause error) {
		invalidatedMutex.Lock()
		defer invalidatedMutex.Unlock()
		failures++
		if firstFailure == nil {
			firstFailure = fmt.Errorf("signature %s: %w", signatureID, cause)
		}
	}

	if len(approvalList.ICLAs) > 0 && !invalidateICLAsOnApprovalListRemoval {
		log.WithFields(f).Debugf("skipping invalidation of %d icla record(s) - ICLAs are not tied to the company approved list", len(approvalList.ICLAs))
	}

	if approvalList.ICLAs != nil && invalidateICLAsOnApprovalListRemoval {
		var iclaWg sync.WaitGroup
		//Iterate iclas
		iclaWg.Add(len(approvalList.ICLAs))
		log.WithFields(f).Debug("invalidating signature icla records... ")
		for _, icla := range approvalList.ICLAs {
			go func(icla *models.IclaSignature) {
				defer iclaWg.Done()
				// a panic in this goroutine would kill the whole process - contain it here,
				// without dereferencing anything that could re-panic inside the handler
				defer func() {
					if r := recover(); r != nil {
						sigID := nilSignatureEntry
						if icla != nil {
							sigID = icla.SignatureID
						}
						recheckFailed(sigID, fmt.Errorf("panic: %v", r))
						log.WithFields(f).Errorf("recovered from panic while invalidating signature: %s - skipping record: %v", sigID, r)
					}
				}()
				if icla == nil {
					log.WithFields(f).Warn("nil icla entry - skipping")
					return
				}
				signature, sigErr := repo.GetSignature(ctx, icla.SignatureID)
				if sigErr != nil {
					recheckFailed(icla.SignatureID, sigErr)
					log.WithFields(f).Warnf("unable to fetch signature for ID: %s ", icla.SignatureID)
					return
				}
				// Grab user record
				if signature.SignatureReferenceID == "" {
					log.WithFields(f).Warnf("no signatureReferenceID for signature: %+v ", signature)
					return
				}

				user, invalidated, verifyErr := repo.verifyUserApprovals(ctx, signature.SignatureReferenceID, signature.SignatureID, claManager, approvalList)
				if verifyErr != nil {
					recheckFailed(signature.SignatureID, verifyErr)
					log.WithFields(f).Warnf("unable to verify user: %s ", signature.SignatureReferenceID)
					return
				}
				if !invalidated {
					return
				}
				invalidatedMutex.Lock()
				invalidatedICLAs = append(invalidatedICLAs, icla)
				invalidatedMutex.Unlock()
				// Map representing CLA types against email ....
				email := getBestEmail(user)
				// Log Event - use a per-goroutine copy of the event args
				entryEventArgs := *eventArgs
				entryEventArgs.EventData = &events.SignatureInvalidatedApprovalRejectionEventData{
					SignatureID: icla.SignatureID,
					CLAManager:  claManager,
					CLAGroupID:  signature.ProjectID,
					Email:       email,
					GHUsername:  user.GithubUsername,
				}
				repo.eventsService.LogEventWithContext(ctx, &entryEventArgs)
			}(icla)
		}
		iclaWg.Wait()
	}

	if approvalList.ECLAs != nil {
		var eclaWg sync.WaitGroup
		log.WithFields(f).Debug("invalidating signature ecla records... ")
		// Iterate eclas
		eclaWg.Add(len(approvalList.ECLAs))
		for _, ecla := range approvalList.ECLAs {
			go func(ecla *models.Signature) {
				defer eclaWg.Done()
				// a panic in this goroutine would kill the whole process - contain it here,
				// without dereferencing anything that could re-panic inside the handler
				defer func() {
					if r := recover(); r != nil {
						sigID := nilSignatureEntry
						if ecla != nil {
							sigID = ecla.SignatureID
						}
						recheckFailed(sigID, fmt.Errorf("panic: %v", r))
						log.WithFields(f).Errorf("recovered from panic while invalidating signature: %s - skipping record: %v", sigID, r)
					}
				}()
				if ecla == nil {
					log.WithFields(f).Warn("nil ecla entry - skipping")
					return
				}
				// Grab user record
				if ecla.SignatureReferenceID == "" {
					log.WithFields(f).Warnf("no signatureReferenceID for signature: %+v ", ecla)
					return
				}
				user, invalidated, verifyErr := repo.verifyUserApprovals(ctx, ecla.SignatureReferenceID, ecla.SignatureID, claManager, approvalList)
				if verifyErr != nil {
					recheckFailed(ecla.SignatureID, verifyErr)
					log.WithFields(f).Warnf("unable to verify user: %s ", ecla.SignatureReferenceID)
					return
				}
				if !invalidated {
					return
				}
				invalidatedMutex.Lock()
				invalidatedECLAs = append(invalidatedECLAs, ecla)
				invalidatedMutex.Unlock()
				email := getBestEmail(user)
				// Log Event - use a per-goroutine copy of the event args
				entryEventArgs := *eventArgs
				entryEventArgs.EventData = &events.SignatureInvalidatedApprovalRejectionEventData{
					SignatureID: ecla.SignatureID,
					CLAManager:  claManager,
					CLAGroupID:  ecla.ProjectID,
					Email:       email,
					GHUsername:  user.GithubUsername,
				}
				repo.eventsService.LogEventWithContext(ctx, &entryEventArgs)
			}(ecla)
		}
		eclaWg.Wait()
	}

	if failures > 0 {
		return invalidatedICLAs, invalidatedECLAs, fmt.Errorf("%d acknowledgment re-check(s) failed - first: %w", failures, firstFailure)
	}
	return invalidatedICLAs, invalidatedECLAs, nil
}

// verify UserApprovals checks user
func (repo repository) verifyUserApprovals(ctx context.Context, userID, signatureID string, claManager *models.User, approvalList *ApprovalList) (*models.User, bool, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.verifyUserApprovals",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"userID":         userID,
	}

	user, err := repo.usersRepo.GetUser(userID)
	if err != nil {
		log.WithFields(f).Warnf("unable to get user record for ID: %s ", userID)
		return nil, false, err
	}
	// GetUser returns (nil, nil) for a missing record - historical signatures may reference
	// deleted users, and invalidating what we cannot re-check would be destructive
	if user == nil {
		log.WithFields(f).Warnf("user record not found for ID: %s - skipping approval re-check for signature: %s", userID, signatureID)
		return nil, false, nil
	}
	email := getBestEmail(user)
	invalidationMetadata := &InvalidationMetadata{
		InvalidatedBy: utils.GetBestUsername(claManager),
		Reason:        ApprovalListRemovalReasonPrefix + approvalList.Criteria + ")",
	}
	invalidated := false

	//authUser := auth.User{
	//	Email:    claManager.LfEmail.String(),
	//	UserName: claManager.LfUsername,
	//}

	if approvalList.Criteria == utils.EmailDomainCriteria {
		// Handle Domains
		log.WithFields(f).Debugf("Handling domain for user email: %s  with approval list: %+v ", email, approvalList.ApprovalList)
		var emails []string
		emails = append(emails, user.Emails...)
		if user.LfEmail != "" {
			emails = append(emails, user.LfEmail.String())
		}
		if len(emails) == 0 {
			log.WithFields(f).Warnf("no emails for user: %s - skipping domain criteria check", user.UserID)
		}
		matched, matchErr := matchEmailsToDomainPatterns(emails, approvalList.ApprovalList)
		if matchErr != nil {
			log.WithFields(f).WithError(matchErr).Warnf("unable to match user: %s emails against removed domain entries - skipping domain criteria check", user.UserID)
		}
		// the coverage veto subsumes the earlier per-field email/GH-username checks
		if matched != nil && *matched {
			if !stillCovered(ctx, f, user, approvalList, signatureID) {
				//Invalidate record
				note := fmt.Sprintf("Signature invalidated (approved set to false) by %s due to %s  removal", utils.GetBestUsername(claManager), utils.EmailDomainCriteria)
				invalidated, err = repo.invalidateApprovedProjectRecord(ctx, signatureID, note, invalidationMetadata)
				if err != nil {
					log.WithFields(f).Warnf("unable to invalidate record for signatureID: %s ", signatureID)
					return user, false, err
				}

				// Update Gerrit group users
				//				if utils.StringInSlice(user.LfUsername, approvalList.GerritICLAECLAs) {
				//					log.WithFields(f).Debugf("removing gerrit user:%s  from claGroup: %s ...", user.LfUsername, approvalList.ClaGroupID)
				//					iclaErr := repo.gerritService.RemoveUserFromGroup(ctx, &authUser, approvalList.ClaGroupID, user.LfUsername, utils.ClaTypeICLA)
				//					if iclaErr != nil {
				//						msg := fmt.Sprintf("unable to remove gerrit user:%s from group:%s", user.LfUsername, approvalList.ClaGroupID)
				//						log.WithFields(f).Warn(msg)
				//					}
				//					eclaErr := repo.gerritService.RemoveUserFromGroup(ctx, &authUser, approvalList.ClaGroupID, user.LfUsername, utils.ClaTypeECLA)
				//					if eclaErr != nil {
				//						msg := fmt.Sprintf("unable to remove gerrit user:%s from group:%s", user.LfUsername, approvalList.ClaGroupID)
				//						log.WithFields(f).Warn(msg)
				//					}
				//				}
			}
		}
	} else if approvalList.Criteria == utils.GitHubOrgCriteria {
		// Handle GH Org Approvals
		if containsFold(approvalList.GitHubUsernames, user.GithubUsername) {
			if !stillCovered(ctx, f, user, approvalList, signatureID) {
				//Invalidate record

				note := fmt.Sprintf("Signature invalidated (approved set to false) by %s due to %s  removal", utils.GetBestUsername(claManager), utils.GitHubOrgCriteria)
				invalidated, err = repo.invalidateApprovedProjectRecord(ctx, signatureID, note, invalidationMetadata)
				if err != nil {
					log.WithFields(f).Warnf("unable to invalidate record for signatureID: %s ", signatureID)
					return user, false, err
				}
			}
		}
	} else if approvalList.Criteria == utils.GitlabOrgCriteria {
		// Handle GitLab group approvals
		if containsFold(approvalList.GitlabUsernames, user.GitlabUsername) {
			if !stillCovered(ctx, f, user, approvalList, signatureID) {
				note := fmt.Sprintf("Signature invalidated (approved set to false) by %s due to %s  removal", utils.GetBestUsername(claManager), utils.GitlabOrgCriteria)
				invalidated, err = repo.invalidateApprovedProjectRecord(ctx, signatureID, note, invalidationMetadata)
				if err != nil {
					log.WithFields(f).Warnf("unable to invalidate record for signatureID: %s ", signatureID)
					return user, false, err
				}
			}
		}
	} else if approvalList.Criteria == utils.GitHubUsernameCriteria || approvalList.Criteria == utils.GitlabUsernameCriteria || approvalList.Criteria == utils.EmailCriteria {
		if stillCovered(ctx, f, user, approvalList, signatureID) {
			return user, false, nil
		}
		note := fmt.Sprintf("Signature invalidated (approved set to false) by %s due to %s  removal", utils.GetBestUsername(claManager), approvalList.Criteria)
		invalidated, err = repo.invalidateApprovedProjectRecord(ctx, signatureID, note, invalidationMetadata)
		if err != nil {
			log.WithFields(f).Warnf("unable to invalidate record for signatureID: %s ", signatureID)
			return user, false, err
		}
	}

	return user, invalidated, nil
}

// effectiveApprovals returns the approval list as it will look after applying the pending
// additions and removals, mirroring persistence: entries are trimmed and deduped like
// buildApprovalAttributeList, and removals stay exact-match on the raw remove entries like
// utils.RemoveItemsFromList
func effectiveApprovals(current, add, remove []string) []string {
	var result []string
	for _, entry := range append(append([]string{}, current...), add...) {
		t := strings.TrimSpace(entry)
		if !utils.StringInSlice(t, result) {
			result = append(result, t)
		}
	}
	return utils.RemoveItemsFromList(result, remove)
}

// userStillApproved reports whether the user remains covered by any approval list criteria.
// The approvalList approval fields must already reflect the full pending update (see
// effectiveApprovals). GitHub organization membership is a network lookup and lives in
// remainingGitHubOrgCoverage; GitLab group membership is not re-checked, like the enforcement
// gate does not evaluate it.
func userStillApproved(user *models.User, approvalList *ApprovalList) bool {
	if user == nil {
		return false
	}
	var emails []string
	emails = append(emails, user.Emails...)
	if user.LfEmail != "" {
		emails = append(emails, user.LfEmail.String())
	}

	for _, email := range emails {
		if containsFold(approvalList.EmailApprovals, email) {
			return true
		}
	}
	// domain entries support the same wildcard patterns the enforcement gate honors
	if matched, err := matchEmailsToDomainPatterns(emails, approvalList.DomainApprovals); err == nil && matched != nil && *matched {
		return true
	}

	// usernames fold like the enforcement gate (EqualFold in EvaluateUserApproval)
	if user.GithubUsername != "" && containsFold(approvalList.GitHubUsernameApprovals, user.GithubUsername) {
		return true
	}
	if user.GitlabUsername != "" && containsFold(approvalList.GitlabUsernameApprovals, user.GitlabUsername) {
		return true
	}

	return false
}

// containsFold reports whether list contains value, comparing with surrounding whitespace
// trimmed and case ignored
func containsFold(list []string, value string) bool {
	value = strings.TrimSpace(value)
	for _, entry := range list {
		if strings.EqualFold(strings.TrimSpace(entry), value) {
			return true
		}
	}
	return false
}

// remainingGitHubOrgCoverage mirrors the enforcement gate's organization check
// (EvaluateUserApproval): the user's public GitHub organizations against the approved
// organizations left after the pending update. undetermined reports a failed lookup, when
// coverage cannot be told either way. No lookup is made without a GitHub username or without
// remaining approved organizations.
func remainingGitHubOrgCoverage(ctx context.Context, user *models.User, approvalList *ApprovalList) (covered bool, undetermined bool) {
	login := strings.TrimSpace(user.GithubUsername)
	if login == "" || len(approvalList.GitHubOrgApprovals) == 0 {
		return false, false
	}
	userOrgs, err := listUserPublicOrgs(ctx, login)
	if err != nil {
		return false, true
	}
	for _, org := range userOrgs {
		if containsFold(approvalList.GitHubOrgApprovals, org) {
			return true, false
		}
	}
	return false, false
}

// stillCovered decides whether an approval list removal leaves the user's acknowledgment
// covered: the list criteria first, then the remaining approved GitHub organizations the way
// the enforcement gate evaluates them. A failed organization lookup counts as covered -
// invalidating what cannot be re-checked would be destructive, and the gate re-evaluates the
// lists on every check regardless of the stored approval flag.
func stillCovered(ctx context.Context, f logrus.Fields, user *models.User, approvalList *ApprovalList, signatureID string) bool {
	if userStillApproved(user, approvalList) {
		log.WithFields(f).Debugf("user: %s still covered by another approval list criteria - skipping invalidation of signature: %s", user.UserID, signatureID)
		return true
	}
	covered, undetermined := remainingGitHubOrgCoverage(ctx, user, approvalList)
	if undetermined {
		log.WithFields(f).Warnf("unable to list the public GitHub organizations of user: %s - cannot tell whether an approved organization still covers signature: %s, skipping its invalidation", user.UserID, signatureID)
		return true
	}
	if covered {
		log.WithFields(f).Debugf("user: %s still covered by an approved GitHub organization - skipping invalidation of signature: %s", user.UserID, signatureID)
	}
	return covered
}

// gitHubOrgRemovalTargets resolves what an approval list organization removal needs before
// anything is written: the members of the removed organizations (through the CLA group's
// repositories and the installed GitHub App) and the company's approved employee
// acknowledgments they are matched against. Any failed lookup fails the removal - a partial
// answer would either exempt members or leave the criterion removed without enforcing it.
func (repo repository) gitHubOrgRemovalTargets(ctx context.Context, projectID, companyID string, removedOrgs []string) ([]string, []*models.Signature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.gitHubOrgRemovalTargets",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"projectID":      projectID,
		"companyID":      companyID,
		"removedOrgs":    removedOrgs,
	}

	// Get repositories by CLAGroup
	repositories, getRepoByCLAGroupErr := repo.repositoriesRepo.GitHubGetRepositoriesByCLAGroup(ctx, projectID, true)
	var noRepositories *utils.GitHubRepositoryNotFound
	if errors.As(getRepoByCLAGroupErr, &noRepositories) {
		repositories = nil
	} else if getRepoByCLAGroupErr != nil {
		msg := fmt.Sprintf("unable to fetch repositories for cla group ID: %s ", projectID)
		log.WithFields(f).WithError(getRepoByCLAGroupErr).Warn(msg)
		return nil, nil, errors.New(msg)
	}
	var ghOrgRepositories []*models.GithubRepository
	var ghOrgs []*models.GithubOrganization
	for _, repository := range repositories {
		// Check for matching organization name in repositories table against approvalList removal GitHub organizations -
		// GitHub organization names are case-insensitive and the gate approves members that way too
		if containsFold(removedOrgs, repository.RepositoryOrganizationName) {
			ghOrgRepositories = append(ghOrgRepositories, repository)
		}
	}

	for _, ghOrgRepo := range ghOrgRepositories {
		ghOrg, getGHOrgErr := repo.ghOrgRepo.GetGitHubOrganization(ctx, ghOrgRepo.RepositoryOrganizationName)
		if getGHOrgErr != nil {
			msg := fmt.Sprintf("unable to get gh org by name: %s ", ghOrgRepo.RepositoryOrganizationName)
			log.WithFields(f).WithError(getGHOrgErr).Warn(msg)
			return nil, nil, errors.New(msg)
		}
		ghOrgs = append(ghOrgs, ghOrg)
	}

	var ghUsernames []string
	for _, ghOrg := range ghOrgs {
		ghOrgUsers, getOrgMembersErr := getOrganizationMembers(ctx, ghOrg.OrganizationName, ghOrg.OrganizationInstallationID)
		if getOrgMembersErr != nil {
			msg := fmt.Sprintf("unable to fetch github organization users for org: %s ", ghOrg.OrganizationName)
			log.WithFields(f).WithError(getOrgMembersErr).Warnf("%s", msg)
			return nil, nil, errors.New(msg)
		}
		ghUsernames = append(ghUsernames, ghOrgUsers...)
	}

	// the members only select whom to re-check - the acknowledgments themselves have to be
	// loaded too, otherwise invalidateSignatures has nothing to iterate
	eclas, eclaErr := repo.approvedEmployeeSignatures(ctx, projectID, companyID)
	if eclaErr != nil {
		msg := fmt.Sprintf("unable to load the employee acknowledgments for company ID: %s project ID: %s", companyID, projectID)
		log.WithFields(f).WithError(eclaErr).Warn(msg)
		return nil, nil, errors.New(msg)
	}
	return utils.RemoveDuplicates(ghUsernames), eclas, nil
}

// gitLabOrgRemovalTargets resolves whom a GitLab group removal re-checks: the removed groups'
// members, through the resolver the API server installs, except the members of the groups that
// stay on the list (the gate approves by membership), plus the company's approved
// acknowledgments. Without a resolver nobody is re-checked, as before one existed.
func (repo repository) gitLabOrgRemovalTargets(ctx context.Context, projectID, companyID string, removedGroups, remainingGroups []string) ([]string, []*models.Signature, error) {
	f := logrus.Fields{
		"functionName":    "v1.signatures.repository.gitLabOrgRemovalTargets",
		utils.XREQUESTID:  ctx.Value(utils.XREQUESTID),
		"projectID":       projectID,
		"companyID":       companyID,
		"removedGroups":   removedGroups,
		"remainingGroups": remainingGroups,
	}
	if gitLabGroupMembers == nil {
		log.WithFields(f).Warn("GitLab group membership resolver not configured - members of the removed groups are not re-checked")
		return nil, nil, nil
	}
	var removedMembers []string
	for _, group := range removedGroups {
		members, err := gitLabGroupMembers(ctx, group)
		if err != nil {
			msg := fmt.Sprintf("unable to fetch GitLab group members for group: %s ", group)
			log.WithFields(f).WithError(err).Warn(msg)
			return nil, nil, errors.New(msg)
		}
		removedMembers = append(removedMembers, members...)
	}
	if len(removedMembers) == 0 {
		return nil, nil, nil
	}
	var coveredMembers []string
	for _, group := range remainingGroups {
		members, err := gitLabGroupMembers(ctx, group)
		if err != nil {
			msg := fmt.Sprintf("unable to fetch GitLab group members for group: %s ", group)
			log.WithFields(f).WithError(err).Warn(msg)
			return nil, nil, errors.New(msg)
		}
		coveredMembers = append(coveredMembers, members...)
	}
	var usernames []string
	for _, member := range removedMembers {
		if !containsFold(coveredMembers, member) {
			usernames = append(usernames, member)
		}
	}
	if len(usernames) == 0 {
		return nil, nil, nil
	}
	eclas, eclaErr := repo.approvedEmployeeSignatures(ctx, projectID, companyID)
	if eclaErr != nil {
		msg := fmt.Sprintf("unable to load the employee acknowledgments for company ID: %s project ID: %s", companyID, projectID)
		log.WithFields(f).WithError(eclaErr).Warn(msg)
		return nil, nil, errors.New(msg)
	}
	return utils.RemoveDuplicates(usernames), eclas, nil
}

// approvedEmployeeSignatures returns the company's employee acknowledgments for the CLA group
// that are still approved and signed - the only records an approval list removal can
// invalidate; re-invalidating an already invalid one would only replace its note and notify
// the contributor again. A failed lookup is returned as such, never as an empty set.
func (repo repository) approvedEmployeeSignatures(ctx context.Context, projectID, companyID string) ([]*models.Signature, error) {
	eclas, err := repo.GetProjectCompanyEmployeeSignatures(ctx, signatures.GetProjectCompanyEmployeeSignaturesParams{
		CompanyID: companyID,
		ProjectID: projectID,
	}, &ApprovalCriteria{})
	if err != nil {
		return nil, err
	}
	if eclas == nil {
		return nil, nil
	}
	approved := make([]*models.Signature, 0, len(eclas.Signatures))
	for _, ecla := range eclas.Signatures {
		if ecla != nil && ecla.SignatureApproved && ecla.SignatureSigned {
			approved = append(approved, ecla)
		}
	}
	return approved, nil
}

// removeColumn is a helper function to remove a given column when we need to zero out the column value - typically the approval list
func (repo repository) removeColumn(ctx context.Context, signatureID, columnName, lock string) (*models.Signature, error) {
	f := logrus.Fields{
		"functionName": "v1.signatures.repository.removeColumn",
		"signatureID":  signatureID,
		"columnName":   columnName,
	}
	log.WithFields(f).Debug("removing column from signature")

	// Update dynamoDB table
	input := &dynamodb.UpdateItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames: map[string]*string{
			"#" + columnName: aws.String(columnName),
		},
		UpdateExpression: aws.String("REMOVE #" + columnName),
		ReturnValues:     aws.String(dynamodb.ReturnValueNone),
	}
	holdApprovalListLock(input, lock)

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("error removing approval lists column %s for signature ID: %s, error: %v", columnName, signatureID, updateErr)
		return nil, approvalListLockLost(updateErr)
	}

	updatedSig, sigErr := repo.GetSignature(ctx, signatureID)
	if sigErr != nil {
		return nil, sigErr
	}
	if updatedSig != nil {
		if storedErr := repo.loadStoredApprovalLists(ctx, updatedSig); storedErr != nil {
			return nil, storedErr
		}
	}

	return updatedSig, nil
}

func (repo repository) AddSigTypeSignedApprovedID(ctx context.Context, signatureID string, val string) error {
	f := logrus.Fields{
		"functionName":            "v1.signatures.repository.AddSigTypeSignedApprovedID",
		utils.XREQUESTID:          ctx.Value(utils.XREQUESTID),
		"signatureID":             signatureID,
		"sigtypeSignedApprovedID": val,
	}
	input := &dynamodb.UpdateItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames: map[string]*string{
			"#signature_project_id_skey": aws.String("sigtype_signed_approved_id"),
		},
		ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{
			":val": {
				S: aws.String(val),
			},
		},
		UpdateExpression: aws.String("SET #signature_project_id_skey = :val"),
	}
	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("unable to update sigtype_signed_approved_id for signature_id: %s with input: %+v, error: %+v",
			signatureID, input, updateErr)
		return updateErr
	}
	return nil
}
func (repo repository) AddUsersDetails(ctx context.Context, signatureID string, userID string) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.AddUserDetails",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
		"userID":         userID,
	}
	userModel, err := repo.usersRepo.GetUser(userID)
	if err != nil {
		return err
	}
	if userModel == nil {
		log.WithFields(f).Error("invalid user_id")
		return fmt.Errorf("invalid user id : %s for signature : %s", userID, signatureID)
	}
	var email string
	if userModel.LfEmail != "" {
		email = userModel.LfEmail.String()
	} else {
		if len(userModel.Emails) > 0 {
			email = userModel.Emails[0]
		}
	}

	// Only add attributes the record is missing - besides avoiding pointless writes, running from
	// a Modify stream event would otherwise re-trigger itself forever for users whose record can
	// never satisfy the caller's emptiness check (for example GitLab-only identities)
	item, itemErr := repo.GetItemSignature(ctx, signatureID)
	if itemErr != nil {
		log.WithFields(f).WithError(itemErr).Warnf("unable to load signature record: %s", signatureID)
		return itemErr
	}
	if item == nil {
		log.WithFields(f).Warnf("signature record not found: %s", signatureID)
		return fmt.Errorf("signature not found : %s", signatureID)
	}

	input := &dynamodb.UpdateItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
	}
	setGhUsername := userModel.GithubUsername != "" && item.UserGithubUsername == ""
	setGhID := userModel.GithubID != "" && item.UserGithubID == ""
	setGlUsername := userModel.GitlabUsername != "" && item.UserGitlabUsername == ""
	setGlID := userModel.GitlabID != "" && item.UserGitlabID == ""
	setLfUsername := userModel.LfUsername != "" && item.UserLFUsername == ""
	setName := userModel.Username != "" && item.UserName == ""
	setEmail := email != "" && item.UserEmail == ""

	ue := utils.NewDynamoUpdateExpression()
	ue.AddAttributeName("#gh_username", SignatureUserGitHubUsername, setGhUsername)
	ue.AddAttributeName("#gh_id", "user_github_id", setGhID)
	ue.AddAttributeName("#gl_username", "user_gitlab_username", setGlUsername)
	ue.AddAttributeName("#gl_id", "user_gitlab_id", setGlID)
	ue.AddAttributeName("#lf_username", "user_lf_username", setLfUsername)
	ue.AddAttributeName("#name", "user_name", setName)
	ue.AddAttributeName("#email", "user_email", setEmail)

	ue.AddAttributeValue(":gh_username", &dynamodb.AttributeValue{S: aws.String(userModel.GithubUsername)}, setGhUsername)
	ue.AddAttributeValue(":gh_id", &dynamodb.AttributeValue{S: aws.String(userModel.GithubID)}, setGhID)
	ue.AddAttributeValue(":gl_username", &dynamodb.AttributeValue{S: aws.String(userModel.GitlabUsername)}, setGlUsername)
	ue.AddAttributeValue(":gl_id", &dynamodb.AttributeValue{S: aws.String(userModel.GitlabID)}, setGlID)
	ue.AddAttributeValue(":lf_username", &dynamodb.AttributeValue{S: aws.String(userModel.LfUsername)}, setLfUsername)
	ue.AddAttributeValue(":name", &dynamodb.AttributeValue{S: aws.String(userModel.Username)}, setName)
	ue.AddAttributeValue(":email", &dynamodb.AttributeValue{S: aws.String(email)}, setEmail)

	ue.AddUpdateExpression("#gh_username = :gh_username", setGhUsername)
	ue.AddUpdateExpression("#gh_id = :gh_id", setGhID)
	ue.AddUpdateExpression("#gl_username = :gl_username", setGlUsername)
	ue.AddUpdateExpression("#gl_id = :gl_id", setGlID)
	ue.AddUpdateExpression("#lf_username = :lf_username", setLfUsername)
	ue.AddUpdateExpression("#name = :name", setName)
	ue.AddUpdateExpression("#email = :email", setEmail)
	if ue.Expression == "" {
		// nothing to update
		log.WithFields(f).Debug("no fields to update")
		return nil
	}
	input.UpdateExpression = aws.String(ue.Expression)
	input.ExpressionAttributeNames = ue.ExpressionAttributeNames
	input.ExpressionAttributeValues = ue.ExpressionAttributeValues
	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("unable to add users details to signature ID: %s with input: %+v, error = %s",
			signatureID, input, updateErr.Error())
		return updateErr
	}

	return nil
}

func (repo repository) AddSignedOn(ctx context.Context, signatureID string) error {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.AddSignedOn",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}
	_, currentTime := utils.CurrentTime()
	input := &dynamodb.UpdateItemInput{
		TableName: aws.String(repo.signatureTableName),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ExpressionAttributeNames: map[string]*string{
			"#signed_on": aws.String("signed_on"),
		},
		ExpressionAttributeValues: map[string]*dynamodb.AttributeValue{
			":current_time": {
				S: aws.String(currentTime),
			},
		},
		UpdateExpression: aws.String("SET #signed_on = :current_time"),
	}

	log.WithFields(f).Debug("updating signed on date...")
	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("unable to signed_on for signature ID: %s using update input: %+v, error = %s",
			signatureID, input, updateErr.Error())
		return updateErr
	}

	log.WithFields(f).Debug("successfully updated signed on date...")
	return nil
}

func (repo repository) GetClaGroupICLASignatures(ctx context.Context, claGroupID string, searchTerm *string, approved, signed *bool, pageSize int64, nextKey string, withExtraDetails bool) (*models.IclaSignatures, error) {
	f := logrus.Fields{
		"functionName":     "v1.signatures.repository.GetClaGroupICLASignatures",
		utils.XREQUESTID:   ctx.Value(utils.XREQUESTID),
		"claGroupID":       claGroupID,
		"searchTerm":       utils.StringValue(searchTerm),
		"withExtraDetails": withExtraDetails,
	}

	condition := expression.Key("signature_project_id").Equal(expression.Value(claGroupID))

	var filter expression.ConditionBuilder
	var filterAdded bool
	filter = addAndCondition(filter, expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_reference_type").Equal(expression.Value(utils.SignatureReferenceTypeUser)), &filterAdded)
	filter = addAndCondition(filter, expression.Name("signature_user_ccla_company_id").AttributeNotExists(), &filterAdded)

	if approved != nil {
		f["approved"] = utils.BoolValue(approved)
		//log.WithFields(f).Debugf("adding filter signature_approved: %t", aws.BoolValue(approved))
		searchTermExpression := expression.Name("signature_approved").Equal(expression.Value(aws.BoolValue(approved)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}
	if signed != nil {
		f["signed"] = utils.BoolValue(signed)
		//log.WithFields(f).Debugf("adding filter signature_signed: %t", aws.BoolValue(signed))
		searchTermExpression := expression.Name("signature_signed").Equal(expression.Value(aws.BoolValue(signed)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	// If no query option was provided for approved and signed and our configuration default is to only show active signatures then we add the required query filters
	if approved == nil && signed == nil && config.GetConfig().SignatureQueryDefault == utils.SignatureQueryDefaultActive {
		filter = addAndCondition(filter, expression.Name("signature_approved").Equal(expression.Value(true)), &filterAdded)
		filter = addAndCondition(filter, expression.Name("signature_signed").Equal(expression.Value(true)), &filterAdded)
	}

	if searchTerm != nil {
		searchTermValue := utils.StringValue(searchTerm)
		f["searchTerm"] = searchTermValue
		log.WithFields(f).Debugf("adding search term filter for: '%s'", searchTermValue)
		searchTermExpression := expression.Name("signature_reference_name_lower").Contains(strings.ToLower(searchTermValue)).
			Or(expression.Name("user_email").Contains(strings.ToLower(searchTermValue))).
			Or(expression.Name("user_lf_username").Contains(strings.ToLower(searchTermValue))).
			Or(expression.Name("user_name").Contains(strings.ToLower(searchTermValue))).
			Or(expression.Name(SignatureUserGitHubUsername).Contains(strings.ToLower(searchTermValue))).
			Or(expression.Name("user_docusign_name").Contains(strings.ToLower(searchTermValue)))
		filter = addAndCondition(filter, searchTermExpression, &filterAdded)
	}

	//log.WithFields(f).Debugf("filter: %+v", filter)

	// Use the builder to create the expression
	expr, err := expression.NewBuilder().
		WithKeyCondition(condition).
		WithFilter(filter).
		WithProjection(buildInvalidationAwareProjection()).
		Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for get cla group icla signatures, claGroupID: %s, error: %v",
			claGroupID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		FilterExpression:          expr.Filter(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(SignatureProjectIDIndex),
	}

	if pageSize == 0 {
		pageSize = DefaultPageSize
	}

	if pageSize > BigPageSize {
		pageSize = BigPageSize
	}

	queryInput.Limit = &pageSize

	// If we have the next key, set the exclusive start key value
	if nextKey != "" {
		// log.WithFields(f).Debugf("Received a nextKey, value: %s", nextKey)
		// The primary key of the first item that this operation will evaluate.
		// and the query key (if not the same)
		queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(nextKey),
			},
			"signature_project_id": {
				S: aws.String(claGroupID),
			},
		}
	}

	var intermediateResponse []*iclaSignatureWithDetails
	var lastEvaluatedKey string
	// Loop until we have all the records
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		// Make the DynamoDB Query API call
		results, errQuery := repo.dynamoDBClient.Query(queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error retrieving icla signatures for project: %s , error: %v",
				claGroupID, errQuery)
			return nil, errQuery
		}

		var dbSignatures []ItemSignature

		unmarshallError := dynamodbattribute.UnmarshalListOfMaps(results.Items, &dbSignatures)
		if unmarshallError != nil {
			log.WithFields(f).Warnf("error unmarshalling icla signatures from database for cla group: %s, error: %v",
				claGroupID, unmarshallError)
			return nil, unmarshallError
		}

		intermediateResponse = append(intermediateResponse, repo.getIntermediateICLAResponse(f, dbSignatures)...)

		//log.WithFields(f).Debugf("LastEvaluatedKey: %+v", results.LastEvaluatedKey["signature_id"])
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}

		if int64(len(intermediateResponse)) >= pageSize {
			break
		}
	}

	if int64(len(intermediateResponse)) > pageSize {
		intermediateResponse = intermediateResponse[0:pageSize]
		lastEvaluatedKey = intermediateResponse[pageSize-1].IclaSignature.SignatureID
	}

	// Append all the responses to our list
	out := &models.IclaSignatures{
		LastKeyScanned: lastEvaluatedKey,
		PageSize:       pageSize,
		ResultCount:    int64(len(intermediateResponse)),
	}

	var iclaSignatures []*models.IclaSignature
	if withExtraDetails {
		iclaSignatures, err = repo.addAdditionalICLAMetaData(f, intermediateResponse)
	} else {
		for _, sig := range intermediateResponse {
			iclaSignatures = append(iclaSignatures, sig.IclaSignature)
		}
	}
	if err != nil {
		return nil, err
	}

	out.List = iclaSignatures
	return out, nil
}

func (repo repository) GetICLAByDate(ctx context.Context, startDate string) ([]ItemSignature, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetICLAs",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"startDate":      startDate,
	}

	var signatures []ItemSignature

	log.WithFields(f).Debug("querying for icla signatures by date...")

	filter := expression.Name("date_created").GreaterThanEqual(expression.Value(startDate)).
		And(expression.Name("signature_type").Equal(expression.Value(utils.SignatureTypeCLA))).
		And(expression.Name("signature_signed").Equal(expression.Value(true))).
		And(expression.Name("signature_approved").Equal(expression.Value(true)))

	// Use the expression builder to create the expression
	expr, err := expression.NewBuilder().WithFilter(filter).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for query icla signatures by date: %v", err)
		return nil, err
	}

	var lastEvaluatedKey map[string]*dynamodb.AttributeValue

	for {
		scanInput := &dynamodb.ScanInput{
			ExpressionAttributeNames:  expr.Names(),
			ExpressionAttributeValues: expr.Values(),
			FilterExpression:          expr.Filter(),
			TableName:                 aws.String(repo.signatureTableName),
			ExclusiveStartKey:         lastEvaluatedKey,
		}

		result, err := repo.dynamoDBClient.Scan(scanInput)
		if err != nil {
			log.WithFields(f).Warnf("error retrieving icla signatures by date: %v", err)
			return nil, err
		}

		log.WithFields(f).Debugf("retrieved %d icla signatures by date", len(result.Items))

		var dbSignatures []ItemSignature

		unmarshallError := dynamodbattribute.UnmarshalListOfMaps(result.Items, &dbSignatures)
		if unmarshallError != nil {
			log.WithFields(f).Warnf("error unmarshalling icla signatures from database by date: %v", unmarshallError)
			return nil, unmarshallError
		}

		signatures = append(signatures, dbSignatures...)

		// log.WithFields(f).Debugf("last evaluated key: %+v", result.LastEvaluatedKey)

		if result.LastEvaluatedKey == nil {
			break
		}
		lastEvaluatedKey = result.LastEvaluatedKey
	}

	return signatures, nil
}

func (repo repository) getIntermediateICLAResponse(f logrus.Fields, dbSignatures []ItemSignature) []*iclaSignatureWithDetails {
	var intermediateResponse []*iclaSignatureWithDetails

	for _, sig := range dbSignatures {
		// Set the signed date/time
		var sigSignedTime string
		// Use the user docusign date signed value if it is present - older signatures do not have this
		if sig.UserDocusignDateSigned != "" {
			// Put the date into a standard format
			t, err := utils.ParseDateTime(sig.UserDocusignDateSigned)
			if err != nil {
				log.WithFields(f).WithError(err).Warnf("unable to parse signature docusign date signed time: %s", sig.UserDocusignDateSigned)
			} else {
				sigSignedTime = utils.TimeToString(t)
			}
		} else if sig.DateCreated != "" {
			// Put the date into a standard format
			t, err := utils.ParseDateTime(sig.DateCreated)
			if err != nil {
				log.WithFields(f).WithError(err).Warnf("unable to parse signature date created time: %s", sig.DateCreated)
			} else {
				sigSignedTime = utils.TimeToString(t)
			}
		}

		intermediateResponse = append(intermediateResponse, &iclaSignatureWithDetails{
			IclaSignature: &models.IclaSignature{
				GithubUsername:         sig.UserGithubUsername,
				GitlabUsername:         sig.UserGitlabUsername,
				UserID:                 sig.SignatureReferenceID,
				LfUsername:             sig.UserLFUsername,
				SignatureApproved:      sig.SignatureApproved,
				SignatureSigned:        sig.SignatureSigned,
				SignatureEmbargoAcked:  true,
				SignatureCreated:       sig.DateCreated,
				SignatureModified:      sig.DateModified,
				SignatureID:            sig.SignatureID,
				SignedOn:               sigSignedTime,
				UserDocusignDateSigned: sigSignedTime,
				UserDocusignName:       sig.UserDocusignName,
				UserEmail:              sig.UserEmail,
				UserName:               sig.UserName,
				InvalidatedAt:          formatStoredTime(sig.DateInvalidated),
				InvalidatedBy:          sig.InvalidatedBy,
				InvalidationReason:     sig.InvalidationReason,
				InvalidationNote:       sig.InvalidationNote,
			},
			SignatureReferenceID: sig.SignatureReferenceID,
		})
	}

	return intermediateResponse
}

func (repo repository) addAdditionalICLAMetaData(f logrus.Fields, intermediateResponse []*iclaSignatureWithDetails) ([]*models.IclaSignature, error) {
	// For some older ICLA signatures, we are missing the user's info, but we have their internal ID - let's look up those values before returning
	responseChannel := make(chan *models.IclaSignature)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*10)
	defer cancel()

	for _, iclaDetails := range intermediateResponse {
		go func(iclaSignatureWithDetails *iclaSignatureWithDetails) {
			userModel, userLookupErr := repo.usersRepo.GetUser(iclaSignatureWithDetails.SignatureReferenceID)
			if userLookupErr != nil || userModel == nil {
				log.WithFields(f).WithError(userLookupErr).Warnf("unable to lookup user with id: %s", iclaSignatureWithDetails.SignatureReferenceID)
			} else {
				// If the GitHub username is empty, see if it was set in the user model
				if iclaSignatureWithDetails.IclaSignature.GithubUsername == "" {
					// Grab and set the GitHub username from the user model
					iclaSignatureWithDetails.IclaSignature.GithubUsername = userModel.GithubUsername
				}
				// If the GitLab username is empty, see if it was set in the user model
				if iclaSignatureWithDetails.IclaSignature.GitlabUsername == "" {
					// Grab and set the GitLab username from the user model
					iclaSignatureWithDetails.IclaSignature.GitlabUsername = userModel.GitlabUsername
				}
				// If the username is empty, see if it was set in the user model
				if iclaSignatureWithDetails.IclaSignature.UserName == "" {
					if userModel.Username != "" {
						// Grab and set the username
						iclaSignatureWithDetails.IclaSignature.UserName = userModel.Username
					} else if userModel.LfUsername != "" {
						iclaSignatureWithDetails.IclaSignature.UserName = userModel.LfUsername
					}
				}
				// If the user email is empty, see if it was set in the user model
				if iclaSignatureWithDetails.IclaSignature.UserEmail == "" {
					// Grab and set the email from the user record
					iclaSignatureWithDetails.IclaSignature.UserEmail = getBestEmail(userModel)
				}
			}

			responseChannel <- iclaSignatureWithDetails.IclaSignature
		}(iclaDetails)
	}

	var finalResults []*models.IclaSignature
	for i := 0; i < len(intermediateResponse); i++ {
		select {
		case result := <-responseChannel:
			finalResults = append(finalResults, result)
		case <-ctx.Done():
			log.WithError(ctx.Err()).Warnf("timeout during adding additional meta to icla signatures")
			return nil, ctx.Err()
		}
	}

	return finalResults, nil
}

func (repo repository) GetClaGroupCorporateContributors(ctx context.Context, claGroupID string, companyID *string, pageSize *int64, nextKey *string, searchTerm *string) (*models.CorporateContributorList, error) {
	f := logrus.Fields{
		"functionName":   "v1.signatures.repository.GetClaGroupCorporateContributors",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"claGroupID":     claGroupID,
		"companyID":      aws.StringValue(companyID),
	}

	// The total is computed over exactly the row set returned below (company + signed, any approval
	// state, same search term) so paging and the rendered count never disagree
	totalCount, countErr := repo.CountClaGroupCorporateContributors(ctx, claGroupID, companyID, false, searchTerm)
	if countErr != nil {
		return nil, countErr
	}
	log.WithFields(f).Debugf("total corporate contributor count: %d", totalCount)
	term := corporateContributorSearchTerm(searchTerm)
	if term != "" {
		f["searchTerm"] = term
	}
	// If the page size is nil, set it to the default
	if pageSize == nil {
		pageSize = aws.Int64(10)
	}

	if *pageSize > totalCount {
		pageSize = aws.Int64(totalCount)
	}

	log.WithFields(f).Debugf("total corporate contributor count: %d, page size: %d", totalCount, *pageSize)

	// The sigtype_signed_approved_id GSI is not used here: historical acknowledgments may lack the
	// key (the stream stamps it on new writes, no backfill), so the filter goes on the plain
	// attributes. The search term is matched in memory (DynamoDB contains() is case-sensitive), so a
	// search reads the company's rows in bigger evaluation windows to fill the page in fewer round trips
	indexName, condition, filter := corporateContributorQuery(claGroupID, companyID, false)
	evaluationLimit := *pageSize
	if term != "" {
		evaluationLimit = HugePageSize
	}

	// Create our builder
	builder := expression.NewBuilder().WithKeyCondition(condition).WithProjection(buildInvalidationAwareProjection()).WithFilter(filter)

	// Use the builder to create the expression
	expr, err := builder.Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for get cla group icla signatures, claGroupID: %s, error: %v",
			claGroupID, err)
		return nil, err
	}

	// Assemble the query input parameters
	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		FilterExpression:          expr.Filter(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(indexName),
		Limit:                     aws.Int64(evaluationLimit),
	}

	if nextKey != nil {
		log.WithFields(f).Debugf("adding next key to query input: %s", *nextKey)
		queryInput.ExclusiveStartKey = map[string]*dynamodb.AttributeValue{
			"signature_project_id": {
				S: aws.String(claGroupID),
			},
			"signature_id": {
				S: aws.String(*nextKey),
			},
		}
		if indexName == signatureUserCCLACompanyIndex {
			queryInput.ExclusiveStartKey["signature_user_ccla_company_id"] = &dynamodb.AttributeValue{S: companyID}
		}
	}

	out := &models.CorporateContributorList{List: make([]*models.CorporateContributor, 0)}
	if totalCount == 0 {
		return out, nil
	}
	var lastEvaluatedKey string
	// continuationKey is the last row handed out when the page filled up with rows still to come -
	// what the caller passes back as nextKey (DynamoDB's own key is only usable while the page is
	// still being filled)
	var continuationKey string

	currentCount := int64(0)

	for ok := true; ok; ok = lastEvaluatedKey != "" && currentCount < *pageSize {
		// Make the DynamoDB Query API call
		log.WithFields(f).Debug("querying signatures...")
		results, queryErr := repo.dynamoDBClient.Query(queryInput)
		if queryErr != nil {
			log.WithFields(f).Warnf("error retrieving ecla signatures for project: %s, error: %v", claGroupID, queryErr)
			return nil, queryErr
		}

		var dbSignatures []ItemSignature

		err := dynamodbattribute.UnmarshalListOfMaps(results.Items, &dbSignatures)
		if err != nil {
			log.WithFields(f).Warnf("error unmarshalling icla signatures from database for cla group: %s, error: %v",
				claGroupID, err)
			return nil, err
		}

		log.WithFields(f).Debugf("located %d signatures...", len(dbSignatures))
		for i, sig := range dbSignatures {
			if !corporateContributorMatches(&sig, term) {
				continue
			}
			var sigCreatedTime = sig.DateCreated
			t, err := utils.ParseDateTime(sig.DateCreated)
			if err != nil {
				log.WithFields(f).WithError(err).Warn("unable to parse signature date created time")
			} else {
				sigCreatedTime = utils.TimeToString(t)
			}

			// Set the signed date/time
			var sigSignedTime string
			// Use the user docusign date signed value if it is present - older signatures do not have this
			if sig.UserDocusignDateSigned != "" {
				// Put the date into a standard format
				t, err = utils.ParseDateTime(sig.UserDocusignDateSigned)
				if err != nil {
					log.WithFields(f).WithError(err).Warn("unable to parse signature docusign date signed time")
				} else {
					sigSignedTime = utils.TimeToString(t)
				}
			} else {
				// Put the date into a standard format
				t, err = utils.ParseDateTime(sig.DateCreated)
				if err != nil {
					log.WithFields(f).WithError(err).Warn("unable to parse signature date created time")
				} else {
					sigSignedTime = utils.TimeToString(t)
				}
			}

			signatureVersion := fmt.Sprintf("v%s.%s", strconv.Itoa(sig.SignatureDocumentMajorVersion), strconv.Itoa(sig.SignatureDocumentMinorVersion))

			sigName := sig.UserName
			githubID, gitlabID, lfID := sig.UserGithubUsername, sig.UserGitlabUsername, sig.UserLFUsername
			user, userErr := repo.usersRepo.GetUser(sig.SignatureReferenceID)
			if userErr != nil {
				log.WithFields(f).Warnf("unable to get user for id: %s, error: %v ", sig.SignatureReferenceID, userErr)
			}
			if user != nil {
				sigName = firstNonEmpty(sigName, user.Username)
				githubID = firstNonEmpty(githubID, user.GithubUsername)
				gitlabID = firstNonEmpty(gitlabID, user.GitlabUsername)
				lfID = firstNonEmpty(lfID, user.LfUsername)
			}

			out.List = append(out.List, &models.CorporateContributor{
				SignatureID:            sig.SignatureID,
				GithubID:               githubID,
				GitlabID:               gitlabID,
				LinuxFoundationID:      lfID,
				Name:                   sigName,
				SignatureVersion:       signatureVersion,
				Email:                  sig.UserEmail,
				Timestamp:              sigCreatedTime,
				UserDocusignName:       sig.UserDocusignName,
				UserDocusignDateSigned: sigSignedTime,
				SignatureModified:      sig.DateModified,
				SignatureApproved:      sig.SignatureApproved,
				SignatureSigned:        sig.SignatureSigned,
				InvalidatedAt:          formatStoredTime(sig.DateInvalidated),
				InvalidatedBy:          sig.InvalidatedBy,
				InvalidationReason:     sig.InvalidationReason,
				InvalidationNote:       sig.InvalidationNote,
				Note:                   sig.Note,
			})

			// Increment the current count
			currentCount++
			if currentCount >= *pageSize {
				if i+1 < len(dbSignatures) || results.LastEvaluatedKey["signature_id"] != nil {
					continuationKey = sig.SignatureID
				}
				break
			}
		}

		if results.LastEvaluatedKey["signature_id"] != nil && currentCount < *pageSize {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}

	}
	sort.Slice(out.List, func(i, j int) bool {
		return out.List[i].Name < out.List[j].Name
	})

	out.ResultCount = currentCount
	out.TotalCount = totalCount
	// A first page holding every matching row is complete whatever DynamoDB says about the rest
	// of the key range (the remaining items can only be the filtered-out ones)
	if nextKey == nil && currentCount >= totalCount {
		continuationKey = ""
	}
	out.NextKey = continuationKey

	return out, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func corporateContributorFilter(companyID *string, approvedOnly bool) expression.ConditionBuilder {
	filter := expression.Name("signature_user_ccla_company_id").Equal(expression.Value(companyID)).
		And(expression.Name("signature_signed").Equal(expression.Value(true)))
	if approvedOnly {
		filter = filter.And(expression.Name("signature_approved").Equal(expression.Value(true)))
	}
	return filter
}

const signatureUserCCLACompanyIndex = "signature-user-ccla-company-index"

// corporateContributorQuery reads by company + CLA group when a company is given (lfx-self-serve-ops#1494)
func corporateContributorQuery(claGroupID string, companyID *string, approvedOnly bool) (string, expression.KeyConditionBuilder, expression.ConditionBuilder) {
	if aws.StringValue(companyID) == "" {
		return SignatureProjectIDIndex, expression.Key("signature_project_id").Equal(expression.Value(claGroupID)), corporateContributorFilter(companyID, approvedOnly)
	}
	filter := expression.Name("signature_signed").Equal(expression.Value(true))
	if approvedOnly {
		filter = filter.And(expression.Name("signature_approved").Equal(expression.Value(true)))
	}
	condition := expression.Key("signature_user_ccla_company_id").Equal(expression.Value(aws.StringValue(companyID))).
		And(expression.Key("signature_project_id").Equal(expression.Value(claGroupID)))
	return signatureUserCCLACompanyIndex, condition, filter
}

func corporateContributorSearchTerm(searchTerm *string) string {
	if searchTerm == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*searchTerm))
}

func corporateContributorSearchProjection() expression.ProjectionBuilder {
	return buildCountProjection().AddNames(
		expression.Name("signature_reference_name_lower"),
		expression.Name("user_email"),
		expression.Name("user_lf_username"),
		expression.Name("user_name"),
		expression.Name(SignatureUserGitHubUsername),
		expression.Name(SignatureUserGitlabUsername),
		expression.Name("user_docusign_name"),
	)
}

// case-insensitive: DynamoDB contains() is case-sensitive and would miss a mixed-case login
func corporateContributorMatches(sig *ItemSignature, term string) bool {
	if term == "" {
		return true
	}
	for _, value := range []string{sig.SignatureReferenceNameLower, sig.UserEmail, sig.UserLFUsername, sig.UserName,
		sig.UserGithubUsername, sig.UserGitlabUsername, sig.UserDocusignName} {
		if value != "" && strings.Contains(strings.ToLower(value), term) {
			return true
		}
	}
	return false
}

// CountClaGroupCorporateContributors counts the company's signed employee acknowledgments under the
// CLA group - every approval state (the corporate-contributors list total) or approved only (the
// approvedContributorsCount of the organization CLA landing list) - optionally narrowed by the same
// search term as the list
func (repo repository) CountClaGroupCorporateContributors(ctx context.Context, claGroupID string, companyID *string, approvedOnly bool, searchTerm *string) (int64, error) {
	f := logrus.Fields{
		"functionName":   "v1.signature.repository.CountClaGroupCorporateContributors",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"claGroupID":     claGroupID,
		"companyID":      aws.StringValue(companyID),
		"approvedOnly":   approvedOnly,
	}

	pageSize := int64(HugePageSize)
	f["pageSize"] = pageSize
	term := corporateContributorSearchTerm(searchTerm)
	projection := buildCountProjection()
	if term != "" {
		f["searchTerm"] = term
		projection = corporateContributorSearchProjection()
	}

	indexName, condition, filter := corporateContributorQuery(claGroupID, companyID, approvedOnly)

	beforeQuery, _ := utils.CurrentTime()
	log.WithFields(f).Debugf("running total signature count query for claGroupID: %s, companyID: %s", claGroupID, aws.StringValue(companyID))

	expr, err := expression.NewBuilder().WithKeyCondition(condition).WithFilter(filter).WithProjection(projection).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for cla group: %s, error: %v", claGroupID, err)
		return 0, err
	}

	queryInput := &dynamodb.QueryInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		FilterExpression:          expr.Filter(),
		KeyConditionExpression:    expr.KeyCondition(),
		ProjectionExpression:      expr.Projection(),
		TableName:                 aws.String(repo.signatureTableName),
		IndexName:                 aws.String(indexName),
		Limit:                     aws.Int64(pageSize),
	}

	var lastEvaluatedKey string
	var totalCount int64

	// Loop until we have all the records - we'll get a nil lastEvaluatedKey when we're done
	for ok := true; ok; ok = lastEvaluatedKey != "" {
		results, errQuery := repo.dynamoDBClient.QueryWithContext(ctx, queryInput)
		if errQuery != nil {
			log.WithFields(f).Warnf("error querying signatures for cla group: %s, error: %v", claGroupID, errQuery)
			return 0, errQuery
		}

		if term == "" {
			totalCount += *results.Count
		} else {
			var dbSignatures []ItemSignature
			if unmarshalErr := dynamodbattribute.UnmarshalListOfMaps(results.Items, &dbSignatures); unmarshalErr != nil {
				log.WithFields(f).WithError(unmarshalErr).Warnf("error unmarshalling signatures for cla group: %s", claGroupID)
				return 0, unmarshalErr
			}
			for i := range dbSignatures {
				if corporateContributorMatches(&dbSignatures[i], term) {
					totalCount++
				}
			}
		}

		// Set the last evaluated key
		if results.LastEvaluatedKey["signature_id"] != nil {
			lastEvaluatedKey = *results.LastEvaluatedKey["signature_id"].S
			queryInput.ExclusiveStartKey = results.LastEvaluatedKey
		} else {
			lastEvaluatedKey = ""
		}
	}

	log.WithFields(f).Debugf("total signature count query took: %s", time.Since(beforeQuery))

	return totalCount, nil
}

// formatStoredTime normalizes a stored date attribute for the API, leaving an absent one absent
func formatStoredTime(value string) string {
	if value == "" {
		return ""
	}
	return utils.FormatTimeString(value)
}

// EclaAutoCreate this routine updates the CCLA signature record by adjusting the auto_create_ecla column to the specified value
func (repo repository) EclaAutoCreate(ctx context.Context, signatureID string, autoCreateECLA bool) error {
	f := logrus.Fields{
		"functionName":   "v1.signature.repository.EclaAutoCreate",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
		"autoCreateECLA": autoCreateECLA,
	}

	// Build the expression
	expressionUpdate := expression.Set(expression.Name("auto_create_ecla"), expression.Value(autoCreateECLA))

	expr, err := expression.NewBuilder().WithUpdate(expressionUpdate).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for signature: %s, error: %v", signatureID, err)
		return err
	}

	input := &dynamodb.UpdateItemInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ConditionExpression: expr.KeyCondition(),
		TableName:           aws.String(repo.signatureTableName),
		UpdateExpression:    expr.Update(),
	}

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("error updating signature: %s, error: %v", signatureID, updateErr)
		return updateErr
	}

	return nil
}

// ActivateSignature used to activate signature again, in case of deactivated signature found
func (repo repository) ActivateSignature(ctx context.Context, signatureID string) error {
	f := logrus.Fields{
		"functionName":   "v1.signature.repository.ActivateSignature",
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
		"signatureID":    signatureID,
	}

	// Build the expression
	expressionUpdate := expression.
		Set(expression.Name("signature_approved"), expression.Value(true)).
		Set(expression.Name("signature_signed"), expression.Value(false)).
		Set(expression.Name("signature_embargo_acked"), expression.Value(true))

	expr, err := expression.NewBuilder().WithUpdate(expressionUpdate).Build()
	if err != nil {
		log.WithFields(f).Warnf("error building expression for signature: %s, error: %v", signatureID, err)
		return err
	}

	input := &dynamodb.UpdateItemInput{
		ExpressionAttributeNames:  expr.Names(),
		ExpressionAttributeValues: expr.Values(),
		Key: map[string]*dynamodb.AttributeValue{
			"signature_id": {
				S: aws.String(signatureID),
			},
		},
		ConditionExpression: expr.KeyCondition(),
		TableName:           aws.String(repo.signatureTableName),
		UpdateExpression:    expr.Update(),
	}

	_, updateErr := repo.dynamoDBClient.UpdateItem(input)
	if updateErr != nil {
		log.WithFields(f).Warnf("error updating signature: %s, error: %v", signatureID, updateErr)
		return updateErr
	}
	return nil
}

// getGerritUsers is a helper function to fetch the list of gerrit users for the specified type - results are returned through the specified results channel
//func (repo repository) getGerritUsers(ctx context.Context, authUser *auth.User, projectSFID string, claType string, gerritResultChannel chan *GerritUserResponse) {
//	f := logrus.Fields{
//		"functionName":   "v1.signatures.repository.getGerritUsers",
//		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
//		"projectSFID":    projectSFID,
//	}
//	log.WithFields(f).Debugf("querying gerrit for %s gerrit users...", claType)
//	gerritIclaUsers, getGerritQueryErr := repo.gerritService.GetUsersOfGroup(ctx, authUser, projectSFID, claType)
//	if getGerritQueryErr != nil || gerritIclaUsers == nil {
//		msg := fmt.Sprintf("unable to fetch gerrit users for claGroup: %s , claType: %s ", projectSFID, claType)
//		log.WithFields(f).WithError(getGerritQueryErr).Warn(msg)
//		gerritResultChannel <- &GerritUserResponse{
//			gerritGroupResponse: nil,
//			queryType:           claType,
//			Error:               errors.New(msg),
//		}
//		return
//	}
//
//	log.WithFields(f).Debugf("retrieved %d gerrit users for CLA type: %s...", len(gerritIclaUsers.Members), claType)
//	gerritResultChannel <- &GerritUserResponse{
//		gerritGroupResponse: gerritIclaUsers,
//		queryType:           claType,
//		Error:               nil,
//	}
//}

func buildNextKey(indexName string, signature *models.Signature) (string, error) {
	nextKey := make(map[string]*dynamodb.AttributeValue)
	nextKey["signature_id"] = &dynamodb.AttributeValue{S: aws.String(signature.SignatureID)}
	switch indexName {
	// TODO: review all these use-cases
	case SignatureProjectIDIndex:
		nextKey["signature_project_id"] = &dynamodb.AttributeValue{S: aws.String(signature.ProjectID)}
	case SignatureProjectDateIDIndex:
		nextKey["signature_project_id"] = &dynamodb.AttributeValue{S: aws.String(signature.ProjectID)}
		nextKey["date_modified"] = &dynamodb.AttributeValue{S: aws.String(signature.SignatureModified)}
	case SignatureProjectReferenceIndex:
		nextKey["signature_project_id"] = &dynamodb.AttributeValue{S: aws.String(signature.ProjectID)}
		nextKey["signature_reference_id"] = &dynamodb.AttributeValue{S: aws.String(signature.SignatureReferenceID)}
	case SignatureProjectIDSigTypeSignedApprovedIDIndex:
		nextKey["signature_project_id"] = &dynamodb.AttributeValue{S: aws.String(signature.ProjectID)}
		nextKey["signature_signed_approved_id"] = &dynamodb.AttributeValue{S: aws.String(fmt.Sprintf("%t#%t", signature.SignatureSigned, signature.SignatureApproved))}
	case SignatureProjectIDTypeIndex:
		nextKey["signature_project_id"] = &dynamodb.AttributeValue{S: aws.String(signature.ProjectID)}
		nextKey["signature_type"] = &dynamodb.AttributeValue{S: aws.String(signature.SignatureType)}
	case SignatureReferenceIndex:
		nextKey["signature_reference_id"] = &dynamodb.AttributeValue{S: aws.String(signature.SignatureReferenceID)}
	case SignatureReferenceSearchIndex:
		nextKey["signature_project_id"] = &dynamodb.AttributeValue{S: aws.String(signature.ProjectID)}
		nextKey["signature_reference_name_lower"] = &dynamodb.AttributeValue{S: aws.String(signature.SignatureReferenceNameLower)}
	}

	return encodeNextKey(nextKey)
}

// encodeNextKey encodes the map as a string
func encodeNextKey(in map[string]*dynamodb.AttributeValue) (string, error) {
	if len(in) == 0 {
		return "", nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// decodeNextKey decodes the next key value into a dynamodb attribute value
func decodeNextKey(str string) (map[string]*dynamodb.AttributeValue, error) {
	f := logrus.Fields{
		"functionName": "v1.events.repository.decodeNextKey",
	}

	sDec, err := base64.StdEncoding.DecodeString(str)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("error decoding string %s", str)
		return nil, err
	}

	var m map[string]*dynamodb.AttributeValue
	err = json.Unmarshal(sDec, &m)
	if err != nil {
		log.WithFields(f).WithError(err).Warnf("error unmarshalling string after decoding: %s", sDec)
		return nil, err
	}

	return m, nil
}

// aclEntries lists the stored signature_acl entries (a string set or a list)
func aclEntries(acl *dynamodb.AttributeValue) []string {
	if acl == nil {
		return nil
	}
	var entries []string
	for _, s := range acl.SS {
		if s != nil {
			entries = append(entries, *s)
		}
	}
	for _, e := range acl.L {
		if e != nil && e.S != nil {
			entries = append(entries, *e.S)
		}
	}
	return entries
}

// actorACLEntry is the raw signature_acl entry naming the acting manager: the LF username itself, or a legacy
// github:<id> entry whose user record carries that LF username (the rule the signature converter applies)
func (repo repository) actorACLEntry(acl *dynamodb.AttributeValue, lfUsername string) (string, error) {
	if lfUsername == "" {
		return "", nil
	}
	entries := aclEntries(acl)
	for _, e := range entries {
		if e == lfUsername {
			return e, nil
		}
	}
	if repo.usersRepo == nil {
		return "", nil
	}
	for _, e := range entries {
		if !strings.HasPrefix(e, "github:") {
			continue
		}
		if id, parseErr := strconv.Atoi(strings.TrimPrefix(e, "github:")); parseErr != nil || id <= 0 {
			continue
		}
		user, err := repo.usersRepo.GetUserByUserName(e, true)
		if err != nil {
			return "", fmt.Errorf("resolving the signature ACL entry %s: %w", e, err)
		}
		if user != nil && user.LfUsername == lfUsername {
			return e, nil
		}
	}
	return "", nil
}

// managerCondition makes the write succeed only while signature_acl still names the acting CLA manager
func managerCondition(input *dynamodb.UpdateItemInput, aclEntry string) {
	input.ExpressionAttributeNames["#ACL"] = aws.String("signature_acl")
	input.ExpressionAttributeValues[":actor"] = &dynamodb.AttributeValue{S: aws.String(aclEntry)}
	input.ConditionExpression = aws.String("contains(#ACL, :actor)")
}

// notSignatureManager is the typed refusal of a GitHub-organization approval-list write (handlers answer 403)
func notSignatureManager(f logrus.Fields, signatureID string) error {
	msg := fmt.Sprintf("caller is not a CLA manager of signature %s - approval list unchanged", signatureID)
	log.WithFields(f).Warn(msg)
	return NewForbiddenError(msg)
}

func isConditionalCheckFailed(err error) bool {
	aerr, ok := err.(awserr.Error)
	return ok && aerr.Code() == dynamodb.ErrCodeConditionalCheckFailedException
}
