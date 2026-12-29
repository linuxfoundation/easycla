// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package sign

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/github"
	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
	"github.com/sirupsen/logrus"
)

// updateChangeRequest is a helper function that updates PR - typically after the docusign is completed
//
//nolint:gocyclo
func (s service) updateChangeRequest(ctx context.Context, installationID, repositoryID, pullRequestID int64, projectID string) error {
	f := logrus.Fields{
		"functionName":  "v2.sign.helpers.updateChangeRequest",
		"repositoryID":  repositoryID,
		"pullRequestID": pullRequestID,
		"projectID":     projectID,
	}

	githubRepository, ghErr := github.GetGitHubRepository(ctx, installationID, repositoryID)
	if ghErr != nil {
		log.WithFields(f).WithError(ghErr).Warn("unable to get github repository")
		return ghErr
	}
	if githubRepository == nil || githubRepository.Owner == nil {
		msg := "unable to get github repository - repository response is nil or owner is nil"
		log.WithFields(f).Warn(msg)
		return errors.New(msg)
	}
	// log.WithFields(f).Debugf("githubRepository: %+v", githubRepository)
	if githubRepository.Name == nil || githubRepository.Owner.Login == nil {
		msg := fmt.Sprintf("unable to get github repository - missing repository name or owner name for repository ID: %d", repositoryID)
		log.WithFields(f).Warn(msg)
		return errors.New(msg)
	}

	var ghOrg *models.GithubOrganization
	if githubRepository.Owner.Login != nil {
		var ghOrgErr error
		ghOrg, ghOrgErr = s.githubOrgService.GetGitHubOrganizationByName(ctx, *githubRepository.Owner.Login)
		if ghOrgErr != nil {
			log.WithFields(f).WithError(ghOrgErr).Warnf("unable to lookup GitHub organization by name: %s - unable to update GitHub status", *githubRepository.Owner.Login)
			return ghOrgErr
		}
	}

	// the status may only be posted on a repository enrolled in this CLA group under this installation (lfx-self-serve-ops#347)
	enrolled, enrolledErr := s.repositoryService.GetRepositoryByExternalID(ctx, strconv.FormatInt(repositoryID, 10))
	if enrolledErr != nil {
		log.WithFields(f).WithError(enrolledErr).Warn("unable to load the EasyCLA repository record - no status update")
		return repositoryLookupError(enrolledErr)
	}
	if bindErr := repositoryBoundToCLAGroup(enrolled, ghOrg, repositoryID, installationID, projectID); bindErr != nil {
		log.WithFields(f).WithError(bindErr).Warn("repository is not bound to the signature's CLA group - no status update")
		return bindErr
	}
	gitHubOrgName := utils.StringValue(githubRepository.Owner.Login)
	gitHubRepoName := utils.StringValue(githubRepository.Name)

	// Fetch committers
	withCoAuthors := false
	if ghOrg != nil {
		withCoAuthors = github.IsCoAuthorsEnabledForRepo(ghOrg.EnableCoAuthors, gitHubRepoName)
	}
	log.WithFields(f).Debugf("fetching commit authors for PR: %d using repository owner: %s, repo: %s", pullRequestID, gitHubOrgName, gitHubRepoName)
	authors, anyMissing, headSHA, authorsErr := github.GetPullRequestCommitAuthorsAtHead(ctx, s.userService, installationID, int(pullRequestID), gitHubOrgName, gitHubRepoName, withCoAuthors)
	if authorsErr != nil {
		log.WithFields(f).WithError(authorsErr).Warnf("unable to get commit authors for %s/%s for PR: %d", gitHubOrgName, gitHubRepoName, pullRequestID)
		return authorsErr
	}
	log.WithFields(f).Debugf("found %d commit authors for %s/%s for PR: %d", len(authors), gitHubOrgName, gitHubRepoName, pullRequestID)

	// triage signed and unsigned users
	log.WithFields(f).Debugf("triaging %d commit authors for PR: %d using repository %s/%s",
		len(authors), pullRequestID, gitHubOrgName, gitHubRepoName)

	signed, unsigned := github.GetCommitAuthorsSignedStatuses(ctx, s.userService, s.hasUserSigned, projectID, authors)

	log.WithFields(f).Debugf("commit authors status => signed: %d and missing: %d", len(signed), len(unsigned))
	if ghOrg != nil {
		var allowlisted []*github.UserCommitSummary
		unsigned, allowlisted = github.SkipAllowlistedBots(s.eventsService, ghOrg, gitHubRepoName, projectID, unsigned)
		if len(allowlisted) > 0 {
			log.WithFields(f).Debugf("adding %d allowlisted actors to signed list", len(allowlisted))
			signed = append(signed, allowlisted...)
		}
		log.WithFields(f).Debugf("commit authors status after allowlisting bots => signed: %d, missing: %d, allowlisted: %d", len(signed), len(unsigned), len(allowlisted))
	}
	signed = github.DedupAndSortCommitSummaries(signed)
	unsigned = github.DedupAndSortCommitSummaries(unsigned)

	// update pull request
	updateErr := github.UpdatePullRequestAtHead(ctx, installationID, int(pullRequestID), gitHubOrgName, gitHubRepoName, githubRepository.ID, signed, unsigned, anyMissing, s.ClaV1ApiURL, s.claLandingPage, s.claLogoURL, headSHA)
	if updateErr != nil {
		log.WithFields(f).Debugf("unable to update PR: %d", pullRequestID)
		return updateErr
	}

	return nil
}

// hasUserSigned checks to see if the user has signed an ICLA or ECLA for the project, returns:
// false, false, nil if user is not authorized for ICLA or ECLA
// false, false, some error if user is not authorized for ICLA or ECLA - we has some problem looking up stuff
// true, false, nil if user has an ICLA (authorized, but not company affiliation, no error)
// true, true, nil if user has an ECLA (authorized, with company affiliation, no error)
func (s service) hasUserSigned(ctx context.Context, user *models.User, projectID string) (*bool, *bool, error) {
	f := logrus.Fields{
		"functionName": "v2.sign.helpers.hasUserSigned",
		"projectID":    projectID,
		"userID":       user.UserID,
	}
	var hasSigned bool
	var companyAffiliation bool

	approved := true
	signed := true

	// Check for ICLA
	log.WithFields(f).Debugf("checking to see if user has signed an ICLA")
	signature, sigErr := s.signatureService.GetIndividualSignature(ctx, projectID, user.UserID, &approved, &signed)
	if sigErr != nil {
		log.WithFields(f).WithError(sigErr).Warnf("problem checking for ICLA signature for user: %s", user.UserID)
		return &hasSigned, &companyAffiliation, sigErr
	}
	if signature != nil {
		hasSigned = true
		log.WithFields(f).Debugf("ICLA signature check passed for user: %s on project : %s", user.UserID, projectID)
		return &hasSigned, &companyAffiliation, nil // ICLA passes, no company affiliation
	} else {
		log.WithFields(f).Debugf("ICLA signature check failed for user: %s on project: %s - ICLA not signed", user.UserID, projectID)
	}

	// Check for Employee Acknowledgment ECLA
	companyID := user.CompanyID
	log.WithFields(f).Debugf("checking to see if user has signed a ECLA for company: %s", companyID)

	if companyID != "" {
		companyAffiliation = true

		// Get employee signature
		log.WithFields(f).Debugf("ECLA signature check - user has a company: %s - looking for user's employee acknowledgment...", companyID)

		// Load the company - make sure it is valid
		companyModel, compModelErr := s.companyService.GetCompany(ctx, companyID)
		if compModelErr != nil {
			log.WithFields(f).WithError(compModelErr).Warnf("problem looking up company: %s", companyID)
			return &hasSigned, &companyAffiliation, compModelErr
		}
		if companyModel == nil {
			compModelErr = fmt.Errorf("company not found: %s", companyID)
			log.WithFields(f).WithError(compModelErr).Warnf("company record is nil for company: %s", companyID)
			return &hasSigned, &companyAffiliation, compModelErr
		}

		// Check if company is sanctioned before allowing ECLA acknowledgment
		wasSanctioned := companyModel.IsSanctioned
		sanctioned, sanctionErr := s.checkCompanyCompliance(ctx, companyModel)
		if sanctionErr != nil {
			log.WithFields(f).WithError(sanctionErr).Warnf("failed to check company compliance for company: %s", companyID)
			return &hasSigned, &companyAffiliation, sanctionErr
		}
		if sanctioned {
			if !wasSanctioned {
				s.logCompanySanctionedEvent(ctx, companyModel, user, "")
			}
			sanctionedErr := fmt.Errorf("company %s is sanctioned", companyID)
			log.WithFields(f).WithError(sanctionedErr).Error("company is sanctioned")
			return &hasSigned, &companyAffiliation, sanctionedErr
		}

		// Load the CLA Group - make sure it is valid
		claGroupModel, claGroupModelErr := s.claGroupService.GetCLAGroup(ctx, projectID)
		if claGroupModelErr != nil {
			log.WithFields(f).WithError(claGroupModelErr).Warnf("problem looking up project: %s", projectID)
			return &hasSigned, &companyAffiliation, claGroupModelErr
		}

		employeeSigned, err := s.signatureService.ProcessEmployeeSignature(ctx, companyModel, claGroupModel, user)

		if err != nil {
			log.WithFields(f).WithError(err).Warnf("problem looking up employee signature for company: %s", companyID)
			return &hasSigned, &companyAffiliation, err
		}
		if employeeSigned != nil {
			hasSigned = *employeeSigned
		}

	} else {
		log.WithFields(f).Debugf("ECLA signature check - user does not have a company ID assigned - skipping...")
	}

	return &hasSigned, &companyAffiliation, nil
}

// errRepositoryNotBound marks a callback whose repository or installation does not belong to the signature's CLA group
var errRepositoryNotBound = errors.New("repository is not bound to the signature's CLA group")

// repositoryLookupError marks a missing repository record as unbound; any other lookup failure is returned as is so the
// callback is retried
func repositoryLookupError(err error) error {
	var notFound *utils.GitHubRepositoryNotFound
	if errors.As(err, &notFound) {
		return fmt.Errorf("%w: %v", errRepositoryNotBound, err)
	}
	return err
}

// repositoryBoundToCLAGroup refuses a status update unless the repository is an enabled EasyCLA repository of projectID
// whose GitHub organization owns installationID (lfx-self-serve-ops#347)
func repositoryBoundToCLAGroup(repo *models.GithubRepository, ghOrg *models.GithubOrganization, repositoryID, installationID int64, projectID string) error {
	if repo == nil {
		return fmt.Errorf("%w: repository %d is not registered in EasyCLA", errRepositoryNotBound, repositoryID)
	}
	if !repo.Enabled {
		return fmt.Errorf("%w: repository %d is disabled", errRepositoryNotBound, repositoryID)
	}
	if repo.RepositoryClaGroupID != projectID {
		return fmt.Errorf("%w: repository %d belongs to CLA group %s, not %s", errRepositoryNotBound, repositoryID, repo.RepositoryClaGroupID, projectID)
	}
	if ghOrg == nil {
		return fmt.Errorf("%w: github organization of repository %d is not registered in EasyCLA", errRepositoryNotBound, repositoryID)
	}
	if ghOrg.OrganizationInstallationID != installationID {
		return fmt.Errorf("%w: installation %d is not the installation of organization %s (%d)", errRepositoryNotBound, installationID, ghOrg.OrganizationName, ghOrg.OrganizationInstallationID)
	}
	return nil
}
