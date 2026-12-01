// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package logging

import (
	"crypto/rand"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
)

// LogFormatText the text logging format
const LogFormatText = "text"

// LogFormatJSON the json logging format
const LogFormatJSON = "json"

// LogFormatDefault is the default logging format
const LogFormatDefault = LogFormatText

var logger = logrus.New()
var logFormat = ""

// GetLogFormat returns the configured logging format
func GetLogFormat() string {
	return logFormat
}

// IsJSONLogFormat returns true if the logging format is JSON
func IsJSONLogFormat() bool {
	return logFormat == LogFormatJSON
}

// IsTextLogFormat returns true if the logging format is text
func IsTextLogFormat() bool {
	return logFormat == LogFormatText
}

// init initializes the logger
func init() {
	logFormat = os.Getenv("LOG_FORMAT")
	// default log format is text
	if logFormat == "" {
		logFormat = LogFormatDefault
	}
	if logFormat != LogFormatJSON && logFormat != LogFormatText {
		fmt.Printf("Unsupported logging format format: '%s' - setting value to default: '%s'\n", logFormat, LogFormatDefault)
		logFormat = LogFormatDefault
	}

	if logFormat == LogFormatJSON {
		// Log as JSON instead of the default ASCII formatter.
		logger.SetFormatter(UTCFormatter{
			Formatter: &logrus.JSONFormatter{
				TimestampFormat: time.RFC3339,
				PrettyPrint:     false,
			},
		})
	} else {
		// Log as text
		logger.SetFormatter(UTCFormatter{
			Formatter: &logrus.TextFormatter{
				DisableColors:   false,
				TimestampFormat: time.RFC3339,
				FullTimestamp:   true,
			},
		})
	}

	// Default log level
	logger.SetLevel(logrus.InfoLevel)

	envLogLevel := os.Getenv("LOG_LEVEL")
	switch strings.ToLower(envLogLevel) {
	case "panic":
		logger.SetLevel(logrus.PanicLevel)
	case "fatal":
		logger.SetLevel(logrus.FatalLevel)
	case "error":
		logger.SetLevel(logrus.ErrorLevel)
	case "warn", "warning":
		logger.SetLevel(logrus.WarnLevel)
	case "info":
		logger.SetLevel(logrus.InfoLevel)
	case "debug":
		logger.SetLevel(logrus.DebugLevel)
	case "trace":
		logger.SetLevel(logrus.TraceLevel)
	}
	logger.Infof("Logger Format           : %s", logFormat)
	logger.Infof("Logger Level            : %s", logger.GetLevel())
}

// GetLogger returns an instance of our logger
func GetLogger() *logrus.Logger {
	return logger
}

// WithField log message with field
func WithField(key string, value interface{}) *logrus.Entry {
	return logger.WithField(key, value)
}

// Warn log message
func Warn(msg string) {
	logger.Warn(msg)
}

// Warnf log message
func Warnf(msg string, args ...interface{}) {
	logger.Warnf(msg, args...)
}

// Info log message
func Info(msg string) {
	logger.Info(msg)
}

// Infof log message
func Infof(msg string, args ...interface{}) {
	logger.Infof(msg, args...)
}

// Debug log message
func Debug(msg string) {
	logger.Debug(msg)
}

// Debugf log message
func Debugf(msg string, args ...interface{}) {
	logger.Debugf(msg, args...)
}

// Error log message with fields
func Error(trace string, err error) {
	logger.WithFields(logrus.Fields{
		"line": trace,
	}).Error(err)
}

// Fatal log message
func Fatal(args ...interface{}) {
	logger.Fatal(args...)
}

// Fatalf log message
func Fatalf(msg string, args ...interface{}) {
	logger.Fatalf(msg, args...)
}

// Panic log message
func Panic(args ...interface{}) {
	logger.Panic(args...)
}

// Panicf log message
func Panicf(msg string, args ...interface{}) {
	logger.Panicf(msg, args...)
}

// Println log message
func Println(args ...interface{}) {
	logger.Println(args...)
}

// Printf ...
func Printf(msg string, args ...interface{}) {
	logger.Printf(msg, args...)
}

// WithFields logs a message with fields
func WithFields(fields logrus.Fields) *logrus.Entry {
	return logger.WithFields(fields)
}

// WithError logs a message with the specified error
func WithError(err error) *logrus.Entry {
	return logger.WithField("error", err)
}

// Trace returns the source code line and function name (of the calling function)
func Trace() (line string) {
	pc := make([]uintptr, 15)
	n := runtime.Callers(2, pc)
	frames := runtime.CallersFrames(pc[:n])
	frame, _ := frames.Next()

	return fmt.Sprintf("%s,:%d %s\n", frame.File, frame.Line, frame.Function)
}

// GenerateUUID is function to generate our own uuid if the google uuid throws error
func GenerateUUID() string {
	Debug("entering func generateUUID")
	b := make([]byte, 16)
	_, err := rand.Read(b)
	if err != nil {
		Error(Trace(), err)
		return ""
	}
	theUUID := fmt.Sprintf("%x-%x-%x-%x-%x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
	return theUUID
}

// GetRequestID is function to generate uuid as request id if client doesn't pass X-REQUEST-ID request header
func GetRequestID(requestIDParams *string) string {
	Debug("entering func getRequestID")
	//generate UUID as request ID if it doesn't exist in request header
	if requestIDParams == nil || *requestIDParams == "" {
		theUUID, err := uuid.NewUUID()
		newUUID := ""
		if err == nil {
			newUUID = theUUID.String()
		} else {
			newUUID = GenerateUUID()
		}
		requestIDParams = &newUUID
	}
	return *requestIDParams
}
