// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package my_clas

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v2/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/sss"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	organizationService "github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type screenCatalogue struct {
	org   *memberService.B2BOrg
	err   error
	calls []string
}

func (c *screenCatalogue) GetB2BOrg(_ context.Context, uid string) (*memberService.B2BOrg, error) {
	c.calls = append(c.calls, uid)
	return c.org, c.err
}

// with the switch on the screener reads the catalogue; the Organization Service host of this test does not resolve,
// so a read that still went there could only end as "unavailable"
func TestScreenCompanyReadsTheCatalogue(t *testing.T) {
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
	updated.MemberService.ReadOrgEnabled = true
	load(updated)
	organizationService.InitClient("https://organization.catalogue.invalid", nil)
	const sfid = "0014100000Te0lqAAB"
	screener := func(client sssStatusClient) *sssScreener {
		return &sssScreener{client: client, enabled: true, required: true, getOrganization: lookupOrganization}
	}

	t.Run("a catalogue organization is screened on its primary domain", func(t *testing.T) {
		catalogue := &screenCatalogue{org: &memberService.B2BOrg{UID: sfid, Name: "Acme Corp", Website: "https://www.acme-site.org", PrimaryDomain: "acme.org", DomainAliases: []string{"acme.io"}}}
		organizationService.SetOrganizationCatalogue(catalogue)
		client := &fakeSSSClient{result: &sss.ScreeningResult{Status: sss.StatusFlagged}}
		flagged, check := screener(client).ScreenCompany(context.Background(), company(false, ""))
		assert.True(t, flagged)
		assert.Equal(t, models.MyClaFlaggedCheckLive, check)
		assert.Equal(t, "acme.org", client.request.Domain)
		assert.Equal(t, []string{sfid}, catalogue.calls)
	})
	t.Run("outside the catalogue keeps the stored flag", func(t *testing.T) {
		catalogue := &screenCatalogue{err: memberService.ErrOrgNotFound}
		organizationService.SetOrganizationCatalogue(catalogue)
		client := &fakeSSSClient{result: &sss.ScreeningResult{Status: sss.StatusClean}}
		flagged, check := screener(client).ScreenCompany(context.Background(), company(true, sanctionOriginSSS))
		assert.True(t, flagged)
		assert.Equal(t, models.MyClaFlaggedCheckUnavailable, check)
		assert.Zero(t, client.calls)
		assert.Len(t, catalogue.calls, 1)
	})
}
