// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package company

import (
	"context"
	"errors"
	"strings"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
)

// signingEntityNames lists the signing entity names of the EasyCLA companies recorded for the account, also under
// its 15-character id.
func (s *service) signingEntityNames(ctx context.Context, companySFID string) []string {
	ids := []string{companySFID}
	if len(companySFID) == 18 {
		ids = append(ids, companySFID[:15])
	}
	var names []string
	seen := map[string]bool{}
	for _, id := range ids {
		companies, err := s.companyRepo.GetCompaniesByExternalID(ctx, id, false)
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
