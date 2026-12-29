// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"errors"
	"slices"
	"strings"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	memberService "github.com/linuxfoundation/easycla/cla-backend-go/v2/member-service"
)

// signingEntityNames lists the signing entity names of every EasyCLA company recorded for the account, under the
// given id and its canonical 18- and 15-character forms.
func (s *service) signingEntityNames(ctx context.Context, companySFID string) []string {
	ids := []string{companySFID}
	for _, id := range []string{companySFID, canonicalSFID(companySFID)} {
		for _, form := range []string{id, shortSFID(id)} {
			if form != "" && !slices.Contains(ids, form) {
				ids = append(ids, form)
			}
		}
	}
	var names []string
	seen := map[string]bool{}
	for _, id := range ids {
		companies, err := s.companyRepo.GetCompaniesByExternalID(ctx, id, true)
		if err != nil {
			var notFound *utils.CompanyNotFound
			if !errors.As(err, &notFound) {
				log.WithField("companySFID", id).WithError(err).Warn("unable to list the signing entity names of the company")
			}
			continue
		}
		for _, company := range companies {
			if company == nil {
				continue
			}
			if name := strings.TrimSpace(company.SigningEntityName); name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	return names
}

func canonicalSFID(id string) string {
	if sfid, valid := memberService.SFID18(id); valid {
		return sfid
	}
	return ""
}

func shortSFID(id string) string {
	if len(id) == 18 {
		return id[:15]
	}
	return ""
}
