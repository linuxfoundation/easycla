// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package organization_service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/client/organizations"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/models"
)

// OrganizationCatalogue reads an organization from the Salesforce B2B catalogue (*member_service.Client satisfies it).
type OrganizationCatalogue interface {
	GetB2BOrg(ctx context.Context, uid string) (*memberService.B2BOrg, error)
}

var (
	catalogueMu sync.RWMutex
	catalogue   OrganizationCatalogue
)

// SetOrganizationCatalogue sets the catalogue ReadOrganization uses; nil keeps the Organization Service path.
func SetOrganizationCatalogue(c OrganizationCatalogue) {
	catalogueMu.Lock()
	defer catalogueMu.Unlock()
	catalogue = c
}

func organizationCatalogue() OrganizationCatalogue {
	catalogueMu.RLock()
	defer catalogueMu.RUnlock()
	return catalogue
}

// CatalogueReadsEnabled reports whether ReadOrganization reads member-service (cla-member-service-read-org-enabled-<stage>).
func CatalogueReadsEnabled() bool {
	return config.GetConfig().MemberService.ReadOrgEnabled && organizationCatalogue() != nil
}

// CatalogueAccountID is the 18-character form of an Account id given in another form when ReadOrganization reads
// member-service, else "".
func CatalogueAccountID(id string) string {
	if !CatalogueReadsEnabled() {
		return ""
	}
	sfid, valid := memberService.SFID18(id)
	if !valid || sfid == id || !strings.HasPrefix(sfid, "001") {
		return ""
	}
	return sfid
}

// ReadOrganization is GetOrganization, read from the Salesforce B2B catalogue when that switch is on; an
// organization the catalogue does not know is the Organization Service's not-found answer.
func (osc *Client) ReadOrganization(ctx context.Context, orgID string) (*models.Organization, error) {
	if !CatalogueReadsEnabled() {
		return osc.GetOrganization(ctx, orgID)
	}
	sfid, valid := memberService.SFID18(orgID)
	if !valid || !strings.HasPrefix(sfid, "001") {
		return nil, organizations.NewGetOrgNotFound()
	}
	org, err := organizationCatalogue().GetB2BOrg(ctx, sfid)
	if err != nil {
		var authErr *memberService.AuthError
		if errors.Is(err, memberService.ErrOrgNotFound) || errors.Is(err, memberService.ErrInvalidSFID) ||
			(errors.As(err, &authErr) && authErr.Status == http.StatusForbidden && !authErr.Token) {
			return nil, organizations.NewGetOrgNotFound()
		}
		return nil, err
	}
	if org == nil {
		return nil, fmt.Errorf("member-service returned no organization for %s", sfid)
	}
	if returned, ok := memberService.SFID18(org.UID); !ok || returned != sfid {
		return nil, fmt.Errorf("member-service returned a different organization for %s", sfid)
	}
	out := &models.Organization{
		ID:                     sfid,
		Name:                   org.Name,
		Link:                   org.Website,
		Domains:                org.PrimaryDomain,
		DomainAlias:            strings.Join(org.DomainAliases, ","),
		Industry:               org.Industry,
		Sector:                 org.Sector,
		TotalEmployees:         org.NumberOfEmployees,
		SalesforceB2BAccountID: sfid,
	}
	if org.NumberOfEmployees > 0 {
		out.Employees = strconv.FormatInt(org.NumberOfEmployees, 10)
	}
	return out, nil
}
