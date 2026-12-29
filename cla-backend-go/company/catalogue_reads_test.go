// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/linuxfoundation/easycla/cla-backend-go/company"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	organizationService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// resolveCatalogue is a member-service stand-in for the organization reads; forbidden fails the test on any call
type resolveCatalogue struct {
	t         *testing.T
	forbidden bool
	org       *memberService.B2BOrg
	err       error
	calls     []string
}

func (c *resolveCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	if c.forbidden {
		c.t.Errorf("member-service must not be called, got GetB2BOrg(%s)", uid)
	}
	c.calls = append(c.calls, uid)
	return c.org, c.err
}

func setResolveCatalogueReads(t *testing.T, readOrg bool, catalogue organizationService.OrganizationCatalogue) {
	t.Helper()
	original := config.GetConfig()
	configPath := filepath.Join(t.TempDir(), "config.json")
	load := func(value config.Config) {
		data, err := json.Marshal(value)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(configPath, data, 0600))
		_, err = config.LoadConfig(configPath, nil, "")
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		load(original)
		organizationService.SetOrganizationCatalogue(nil)
	})
	updated := original
	updated.MemberService.ReadOrgEnabled = readOrg
	load(updated)
	organizationService.SetOrganizationCatalogue(catalogue)
}

func TestResolveCompanyReadsTheCatalogue(t *testing.T) {
	const accountID, shortAccountID = "0014100000Te0G7AAJ", "0014100000Te0G7"
	transport := setupResolveHTTP(t, map[string]string{
		accountID:          `{"ID":"` + accountID + `","Name":"Platform Corp"}`,
		resolveLegacyOrgID: `{"ID":"` + resolveLegacyOrgID + `","Name":"Legacy Ltd"}`,
	}, "")
	orgReads := func() int {
		n := 0
		for _, c := range transport.recorded() {
			if strings.Contains(c, "/organization-service/v1/orgs/") {
				n++
			}
		}
		return n
	}
	noRow := func(t *testing.T, ids ...string) company.IRepository {
		repo := mock_company.NewMockIRepository(gomock.NewController(t))
		repo.EXPECT().GetCompany(gomock.Any(), ids[0]).Return(nil, &utils.CompanyNotFound{CompanyID: ids[0]})
		for _, id := range ids {
			repo.EXPECT().GetCompanyByExternalID(gomock.Any(), id).Return(nil, &utils.CompanyNotFound{CompanySFID: id})
		}
		return repo
	}
	t.Run("virtual company from the catalogue", func(t *testing.T) {
		catalogue := &resolveCatalogue{t: t, org: &memberService.B2BOrg{UID: accountID, Name: "Catalogue Corp"}}
		setResolveCatalogueReads(t, true, catalogue)
		got, err := newResolveService(noRow(t, shortAccountID, accountID)).ResolveCompany(context.Background(), shortAccountID)
		require.NoError(t, err)
		assert.Equal(t, company.VirtualCompany(accountID, "Catalogue Corp"), got)
		assert.Equal(t, []string{accountID}, catalogue.calls)
		assert.Zero(t, orgReads(), "the Organization Service must not be read")
	})
	t.Run("outside the catalogue is not found", func(t *testing.T) {
		setResolveCatalogueReads(t, true, &resolveCatalogue{t: t, err: memberService.ErrOrgNotFound})
		got, err := newResolveService(noRow(t, accountID)).ResolveCompany(context.Background(), accountID)
		var notFound *utils.CompanyNotFound
		require.ErrorAs(t, err, &notFound)
		assert.Nil(t, got)
		assert.Zero(t, orgReads())
	})
	t.Run("a short id outside the catalogue still finds the row under the canonical id", func(t *testing.T) {
		setResolveCatalogueReads(t, true, &resolveCatalogue{t: t, err: memberService.ErrOrgNotFound})
		repo := mock_company.NewMockIRepository(gomock.NewController(t))
		repo.EXPECT().GetCompany(gomock.Any(), shortAccountID).Return(nil, &utils.CompanyNotFound{CompanyID: shortAccountID})
		repo.EXPECT().GetCompanyByExternalID(gomock.Any(), shortAccountID).Return(nil, &utils.CompanyNotFound{CompanySFID: shortAccountID})
		stored := &models.Company{CompanyID: "stored-row", CompanyExternalID: accountID}
		repo.EXPECT().GetCompanyByExternalID(gomock.Any(), accountID).Return(stored, nil)
		got, err := newResolveService(repo).ResolveCompany(context.Background(), shortAccountID)
		require.NoError(t, err)
		assert.Equal(t, stored, got)
		assert.Zero(t, orgReads())
	})
	t.Run("a failed read of the row under the canonical id is not a missing company", func(t *testing.T) {
		setResolveCatalogueReads(t, true, &resolveCatalogue{t: t, err: memberService.ErrOrgNotFound})
		repo := mock_company.NewMockIRepository(gomock.NewController(t))
		repo.EXPECT().GetCompany(gomock.Any(), shortAccountID).Return(nil, &utils.CompanyNotFound{CompanyID: shortAccountID})
		repo.EXPECT().GetCompanyByExternalID(gomock.Any(), shortAccountID).Return(nil, &utils.CompanyNotFound{CompanySFID: shortAccountID})
		readErr := errors.New("table unavailable")
		repo.EXPECT().GetCompanyByExternalID(gomock.Any(), accountID).Return(nil, readErr)
		got, err := newResolveService(repo).ResolveCompany(context.Background(), shortAccountID)
		require.ErrorIs(t, err, readErr)
		assert.Nil(t, got)
	})
	t.Run("a legacy id is not sent to member-service", func(t *testing.T) {
		setResolveCatalogueReads(t, true, &resolveCatalogue{t: t, forbidden: true})
		got, err := newResolveService(noRow(t, resolveLegacyOrgID)).ResolveCompany(context.Background(), resolveLegacyOrgID)
		var notFound *utils.CompanyNotFound
		require.ErrorAs(t, err, &notFound)
		assert.Nil(t, got)
		assert.Zero(t, orgReads())
	})
	t.Run("switch off keeps the Organization Service", func(t *testing.T) {
		setResolveCatalogueReads(t, false, &resolveCatalogue{t: t, forbidden: true})
		got, err := newResolveService(noRow(t, resolveLegacyOrgID)).ResolveCompany(context.Background(), resolveLegacyOrgID)
		require.NoError(t, err)
		assert.Equal(t, company.VirtualCompany(resolveLegacyOrgID, "Legacy Ltd"), got)
		assert.Equal(t, 1, orgReads())
	})
}
