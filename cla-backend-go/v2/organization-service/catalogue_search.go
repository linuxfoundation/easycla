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

	"github.com/linuxfoundation/easycla/cla-backend-go/config"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/client/organizations"
	"github.com/linuxfoundation/easycla/cla-backend-go/v2/organization-service/models"
	"github.com/sirupsen/logrus"
)

// CatalogueSearcher searches the Salesforce B2B catalogue (*member_service.Client satisfies it).
type CatalogueSearcher interface {
	GetB2BOrg(ctx context.Context, uid string) (*memberService.B2BOrg, error)
	SearchB2BOrgs(ctx context.Context, name string, limit int) ([]*memberService.B2BOrg, bool, error)
	FindB2BOrgsByDomain(ctx context.Context, website string, limit int) ([]*memberService.B2BOrg, bool, error)
}

// ErrSearchFilter reports a $filter the catalogue search does not know: it takes "name eq <name>" and "website eq <website>".
var ErrSearchFilter = errors.New("unsupported organization search filter")

// ErrCatalogueUnavailable reports a catalogue search that got no answer; the cause is logged, never returned.
var ErrCatalogueUnavailable = errors.New("the organization catalogue is not available")

// lookupPage is how many catalogue matches a lookup reads to tell one match from several
const lookupPage = 1000

var catalogueSearcher CatalogueSearcher

// SetCatalogueSearcher sets the catalogue the organization searches read; nil keeps the Organization Service path.
func SetCatalogueSearcher(c CatalogueSearcher) {
	catalogueMu.Lock()
	defer catalogueMu.Unlock()
	catalogueSearcher = c
}

func organizationSearcher() CatalogueSearcher {
	catalogueMu.RLock()
	defer catalogueMu.RUnlock()
	return catalogueSearcher
}

// CatalogueSearchEnabled reports whether organization searches read the Salesforce B2B catalogue (cla-catalogue-search-enabled-<stage>).
func CatalogueSearchEnabled() bool {
	return config.GetConfig().MemberService.CatalogueSearchEnabled && organizationSearcher() != nil
}

// SearchOrganizations is SearchOrganizationPage, read from the Salesforce B2B catalogue when that switch is on: a
// website finds the organizations that have it as primary domain, a name the organizations whose name contains it.
func (osc *Client) SearchOrganizations(ctx context.Context, orgName, websiteName, filter string, limit int64) ([]*models.Organization, bool, error) {
	if !CatalogueSearchEnabled() {
		return osc.SearchOrganizationPage(ctx, orgName, websiteName, filter, limit)
	}
	exactName := ""
	if filter = strings.TrimSpace(filter); filter != "" {
		field, value, ok := strings.Cut(filter, " eq ")
		if value = strings.TrimSpace(value); len(value) > 1 && strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") {
			value = value[1 : len(value)-1]
		}
		switch field = strings.ToLower(strings.TrimSpace(field)); {
		case ok && value != "" && field == "name":
			orgName, exactName, websiteName = value, value, ""
		case ok && value != "" && field == "website":
			websiteName = value
		default:
			return nil, false, fmt.Errorf("%w: %s", ErrSearchFilter, filter)
		}
	}
	var found []*memberService.B2BOrg
	var more bool
	var err error
	// the catalogue also matches a name against the domains of an organization: those rows are left out
	nameTerm := ""
	if strings.TrimSpace(websiteName) != "" {
		found, more, err = organizationSearcher().FindB2BOrgsByDomain(ctx, websiteName, int(limit))
	} else {
		nameTerm = strings.ToLower(strings.TrimSpace(orgName))
		found, more, err = organizationSearcher().SearchB2BOrgs(ctx, orgName, int(limit))
	}
	if err != nil {
		return nil, false, catalogueUnavailable(ctx, "SearchOrganizations", err)
	}
	orgs := make([]*models.Organization, 0, len(found))
	for _, org := range found {
		if org == nil || !strings.Contains(strings.ToLower(org.Name), nameTerm) ||
			(exactName != "" && !strings.EqualFold(strings.TrimSpace(org.Name), exactName)) {
			continue
		}
		orgs = append(orgs, catalogueOrganization(org))
	}
	return orgs, more, nil
}

// LookupOrganization is SearchOrgLookup, read from the Salesforce B2B catalogue when that switch is on: a website
// resolves to the one organization that has it as primary domain, a name to the one organization of exactly that
// name; no match, several matches or more matches than one page are the Organization Service's not-found answer.
func (osc *Client) LookupOrganization(ctx context.Context, orgName, websiteName *string) (*organizations.LookupOK, error) {
	if !CatalogueSearchEnabled() {
		return osc.SearchOrgLookup(ctx, orgName, websiteName)
	}
	name, website := strings.TrimSpace(utils.StringValue(orgName)), strings.TrimSpace(utils.StringValue(websiteName))
	var found []*memberService.B2BOrg
	var more bool
	var err error
	if website != "" {
		found, more, err = organizationSearcher().FindB2BOrgsByDomain(ctx, website, lookupPage)
	} else {
		var named []*memberService.B2BOrg
		named, more, err = organizationSearcher().SearchB2BOrgs(ctx, name, lookupPage)
		for _, org := range named {
			if org != nil && strings.EqualFold(strings.TrimSpace(org.Name), name) {
				found = append(found, org)
			}
		}
	}
	if err != nil {
		return nil, catalogueUnavailable(ctx, "LookupOrganization", err)
	}
	if more || len(found) != 1 || found[0] == nil {
		return nil, organizations.NewLookupNotFound()
	}
	org := catalogueOrganization(found[0])
	return &organizations.LookupOK{Payload: &models.Lookup{
		ID:        org.ID,
		Name:      org.Name,
		Link:      org.Link,
		Industry:  org.Industry,
		Sector:    org.Sector,
		Employees: org.Employees,
	}}, nil
}

func catalogueUnavailable(ctx context.Context, functionName string, err error) error {
	log.WithFields(logrus.Fields{
		"functionName":   "v2.organization-service." + functionName,
		utils.XREQUESTID: ctx.Value(utils.XREQUESTID),
	}).WithError(err).Warn("the organization catalogue search failed")
	return ErrCatalogueUnavailable
}

// CatalogueAccount reads one Account from the Salesforce B2B catalogue for the organization search, whatever the
// organization-read switch says; nil when the catalogue has no such Account.
func (osc *Client) CatalogueAccount(ctx context.Context, orgID string) (*models.Organization, error) {
	searcher := organizationSearcher()
	sfid, valid := memberService.SFID18(orgID)
	if searcher == nil || !valid || !strings.HasPrefix(sfid, "001") {
		return nil, nil
	}
	org, err := searcher.GetB2BOrg(ctx, sfid)
	if err != nil {
		var authErr *memberService.AuthError
		if errors.Is(err, memberService.ErrOrgNotFound) || errors.Is(err, memberService.ErrInvalidSFID) ||
			(errors.As(err, &authErr) && authErr.Status == http.StatusForbidden && !authErr.Token) {
			return nil, nil
		}
		return nil, err
	}
	if org == nil {
		return nil, nil
	}
	if returned, ok := memberService.SFID18(org.UID); !ok || returned != sfid {
		return nil, fmt.Errorf("member-service returned a different organization for %s", sfid)
	}
	account := *org
	account.UID = sfid
	return catalogueOrganization(&account), nil
}

func catalogueOrganization(org *memberService.B2BOrg) *models.Organization {
	out := &models.Organization{
		ID:                     org.UID,
		Name:                   org.Name,
		Link:                   org.Website,
		Domains:                org.PrimaryDomain,
		DomainAlias:            strings.Join(org.DomainAliases, ","),
		Industry:               org.Industry,
		Sector:                 org.Sector,
		TotalEmployees:         org.NumberOfEmployees,
		SalesforceB2BAccountID: org.UID,
	}
	if org.NumberOfEmployees > 0 {
		out.Employees = strconv.FormatInt(org.NumberOfEmployees, 10)
	}
	return out
}
