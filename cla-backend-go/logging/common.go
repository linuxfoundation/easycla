// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package logging

import (
	"net/url"
	"strings"

	log "github.com/sirupsen/logrus"
)

// RequestTarget keeps search values out of request logs and trace attributes.
func RequestTarget(u *url.URL) string {
	if u.RawQuery != "" {
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return u.EscapedPath()
		}
		for key := range query {
			if strings.EqualFold(key, "searchTerm") {
				return u.EscapedPath()
			}
		}
	}
	return u.RequestURI()
}

// UTCFormatter structure for logging
type UTCFormatter struct {
	log.Formatter
}

// Format handler for UTC time - usage: log.SetFormatter(UTCFormatter{&log.JSONFormatter{}})
func (u UTCFormatter) Format(e *log.Entry) ([]byte, error) {
	e.Time = e.Time.UTC()
	return u.Formatter.Format(e)
}
