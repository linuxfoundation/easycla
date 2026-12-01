// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package emails

import (
	"fmt"
	"html/template"
	"net/url"
	"path"
	"strings"

	log "github.com/linuxfoundation/easycla/cla-backend-go/logging"
	"github.com/linuxfoundation/easycla/cla-backend-go/utils"
)

// CommonEmailParams are part of almost every email it's sent from the system
type CommonEmailParams struct {
	RecipientName    string
	RecipientAddress string
	CompanyName      string
	CompanySFID      string
}

// ClaManagerInfoParams represents the CLAManagerInfo used inside of the Email Templates
type ClaManagerInfoParams struct {
	LfUsername string
	Email      string
}

// CLAProjectParams is useful struct which keeps cla group project info and also
// know how to render it's corporate console url
type CLAProjectParams struct {
	ExternalProjectName     string
	ProjectSFID             string
	FoundationName          string
	FoundationSFID          string
	SignedAtFoundationLevel bool
	IsFoundation            bool
	CorporateConsole        string
}

// GetProjectFullURL has the logic how to return back it's full url in corporate console
// it checks at SignedAtFoundationLevel flag as well for this specific kind of projects
func (p CLAProjectParams) GetProjectFullURL() template.HTML {
	if p.CorporateConsole == "" {
		return template.HTML(url.QueryEscape(p.ExternalProjectName)) // nolint gosec auto-escape HTML
	}

	u, err := url.Parse(p.CorporateConsole)
	if err != nil {
		log.Warnf("couldn't parse the console url, probably wrong configuration used : %s : %v", p.CorporateConsole, err)
		// at least return the project name so we don't have broken email
		return template.HTML(url.QueryEscape(p.ExternalProjectName)) // nolint gosec auto-escape HTML
	}

	var projectConsolePathURL string
	fullURLHtml := `<a href="%s" target="_blank">%s</a>`
	if p.IsFoundation {
		u.Path = path.Join(u.Path, "foundation", p.FoundationSFID, "cla")
		projectConsolePathURL = u.String()
	} else {
		u.Path = path.Join(u.Path, "foundation", p.FoundationSFID, "project", p.ProjectSFID, "cla")
		projectConsolePathURL = u.String()
	}

	return template.HTML(fmt.Sprintf(fullURLHtml, projectConsolePathURL, p.ExternalProjectName)) // nolint gosec auto-escape HTML
}

// CLAGroupTemplateParams includes the params for the CLAGroupTemplateParams
type CLAGroupTemplateParams struct {
	CorporateConsole string
	OrgLensBase      string
	CLAGroupID       string
	CLAGroupName     string
	// ChildProjectCount indicates how many childProjects are under this CLAGroup
	// this is important for some of the email rendering knowing if claGroup has
	// multiple children
	ChildProjectCount int
	Projects          []CLAProjectParams
	Version           string
}

// OrgLensURL returns the Organization lens page of this CLA Group for the given company, or ""
// when no lens base is configured, in which case templates render their Corporate Console copy
func (claParams CLAGroupTemplateParams) OrgLensURL(companySFID string) string {
	lensURL := utils.OrgLensURL(claParams.OrgLensBase, companySFID, claParams.CLAGroupID)
	log.Infof("e-mail link for company %s and CLA Group %s: %s", companySFID, claParams.CLAGroupID, linkChoice(lensURL))
	return lensURL
}

// linkChoice names the link an e-mail gets, for the log
func linkChoice(lensURL string) string {
	if lensURL == "" {
		return "Corporate Console"
	}
	return "Organization lens"
}

// forCLAGroup keeps the CLA Group the sender named: the project lookup can answer with another CLA Group of the same foundation
func (claParams CLAGroupTemplateParams) forCLAGroup(sender CLAGroupTemplateParams) CLAGroupTemplateParams {
	if sender.CLAGroupID != "" {
		claParams.CLAGroupID = sender.CLAGroupID
		if sender.CLAGroupName != "" {
			claParams.CLAGroupName = sender.CLAGroupName
		}
	}
	return claParams
}

// GetProjectNameOrFoundation returns if the foundationName is set it gets back
// the foundation Name otherwise the ProjectName is  returned
func (claParams CLAGroupTemplateParams) GetProjectNameOrFoundation() string {
	if len(claParams.Projects) == 0 {
		log.Warnf("GetProjectNameOrFoundation called with empty Projects slice (CLAGroupName=%q); rendering as empty string", claParams.CLAGroupName)
		return ""
	}
	project := claParams.Projects[0]
	if claParams.ChildProjectCount == 1 {
		return claParams.Projects[0].ExternalProjectName
	}

	// if multiple return the foundation if present
	if project.FoundationName != "" {
		return project.FoundationName
	}
	//default to project name if nothing works
	return project.ExternalProjectName
}

// Project is used generally in v1 templates because the matching there was 1:1
// it will returns the first element from the projects list
func (claParams CLAGroupTemplateParams) Project() CLAProjectParams {
	if len(claParams.Projects) == 0 {
		log.Warnf("Project called with empty Projects slice (CLAGroupName=%q); rendering as zero CLAProjectParams", claParams.CLAGroupName)
		return CLAProjectParams{}
	}
	return claParams.Projects[0]
}

// GetProjectsOrProject gets the first if single or all of them comma separated
func (claParams CLAGroupTemplateParams) GetProjectsOrProject() string {
	if len(claParams.Projects) == 1 {
		return claParams.Projects[0].ExternalProjectName
	}

	var projectNames []string
	for _, p := range claParams.Projects {
		projectNames = append(projectNames, p.ExternalProjectName)
	}

	return strings.Join(projectNames, ", ")
}
