// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package self_serve_sign

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"testing"

	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/github_organizations"
	v2Sign "github.com/linuxfoundation/easycla/cla-backend-go/v2/sign"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A CCLA request from the lens for a CLA group another company row of the account already holds must not create a second CCLA (lfx-self-serve#7484)
func TestCorporateSigningUsesTheCompanyRowHoldingTheCCLA(t *testing.T) {
	const siblingCompanyID = "3c1d2e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	sibling := &v1Models.Company{CompanyID: siblingCompanyID, CompanyExternalID: testCompanySFID, CompanyName: "Acme Labs"}

	for index, tc := range []struct {
		name          string
		groupRow      *v1Models.Company
		signedCompany string
		legacy        bool
		wantLookups   []string
		wantCompany   string
		wantErrText   string
	}{
		{
			name: "a sibling row holds the CCLA: the request is refused and nothing is created", groupRow: sibling, signedCompany: siblingCompanyID,
			wantLookups: []string{testCompanySFID + "|" + testCLAGroupID}, wantCompany: siblingCompanyID,
			wantErrText: "one or more corporate valid signature exists for Company ID: " + siblingCompanyID + ", Project ID: " + testCLAGroupID,
		},
		{
			name:        "no row holds the CCLA: the default row signs",
			wantLookups: []string{testCompanySFID + "|" + testCLAGroupID}, wantCompany: testCompanyID,
		},
		{
			name: "the legacy entry point does not look for another row", groupRow: sibling, signedCompany: siblingCompanyID, legacy: true,
			wantCompany: testCompanyID,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := setupSigningHTTP(t, false)
			projectSFID := fmt.Sprintf("sibling-row-project-%d", index)
			mappings := &signingMappings{resolutions: []string{testCLAGroupID}, projectSFID: projectSFID}
			groups := &signingGroups{groups: map[string]*v1Models.ClaGroup{testCLAGroupID: signingGroup(testCLAGroupID)}}
			companies, _ := corporateFakes()
			companyRepo := &signingCompanies{model: companies.byExternalID, groupRow: tc.groupRow}
			companyService := &signingCompanyService{}
			signatureService := &signingSignatures{signedCompany: tc.signedCompany}
			signer := v2Sign.NewService("https://cla.signing.invalid", "https://legacy.signing.invalid",
				companyRepo, groups, mappings, companyService, groups, privateKey, &signingUsers{}, signatureService,
				nil, nil, github_organizations.Service{}, nil, "", "", nil, nil, nil, nil, nil, nil, false, false)
			input := corporateInput()
			input.ProjectSfid = &projectSFID
			input.SendAsEmail = true
			input.AuthorityName = "Robin Authority"
			input.AuthorityEmail = "authority@example.org"

			var companyID string
			var signErr error
			if tc.legacy {
				result, legacyErr := signer.RequestCorporateSignature(context.Background(), "manager", "", &models.CorporateSignatureInput{
					ProjectSfid: input.ProjectSfid, CompanySfid: input.CompanySfid, SendAsEmail: input.SendAsEmail,
					AuthorityName: input.AuthorityName, AuthorityEmail: input.AuthorityEmail, ReturnURL: input.ReturnURL,
				})
				signErr = legacyErr
				if result != nil {
					companyID = result.CompanyID
				}
			} else {
				result, lensErr := newCorporateTestService(signer, companies, mappings).RequestCorporateSignature(context.Background(), "manager", "", input)
				signErr = lensErr
				if result != nil {
					companyID = result.CompanyID
				}
			}

			assert.Equal(t, tc.wantLookups, companyRepo.groupLookups)
			assert.Equal(t, tc.wantCompany, signatureService.queriedCompany)
			if tc.wantErrText != "" {
				require.Error(t, signErr)
				assert.Contains(t, signErr.Error(), tc.wantErrText)
				assert.Empty(t, signatureService.saved)
				assert.Empty(t, transport.envelopes)
				assert.Zero(t, companyService.aclCalls)
				return
			}
			require.NoError(t, signErr)
			assert.Equal(t, tc.wantCompany, companyID)
			require.Len(t, signatureService.saved, 1)
			assert.Equal(t, tc.wantCompany, signatureService.saved[0].SignatureReferenceID)
			assert.Equal(t, testCLAGroupID, signatureService.saved[0].SignatureProjectID)
			require.Len(t, transport.envelopes, 1)
		})
	}
}
