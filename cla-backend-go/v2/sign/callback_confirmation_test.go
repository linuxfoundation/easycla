// Copyright The Linux Foundation and each contributor to CommunityBridge.
// SPDX-License-Identifier: MIT

package sign

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	mock_company "github.com/linuxfoundation/easycla/cla-backend-go/company/mocks"
	v1Models "github.com/linuxfoundation/easycla/cla-backend-go/gen/v1/models"
	"github.com/linuxfoundation/easycla/cla-backend-go/signatures"
	mock_signatures "github.com/linuxfoundation/easycla/cla-backend-go/signatures/mocks"
	"github.com/linuxfoundation/easycla/cla-backend-go/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	docuSignSignedAt  = "2026-12-02T01:37:10.6330000Z"
	docuSignCompleted = `{"signers":[{"clientUserId":"s1","status":"completed","signedDateTime":"` + docuSignSignedAt + `","tabs":{"textTabs":[{"tabLabel":"full_name","value":"Jane Signer"},{"tabLabel":"email","value":"jane@corp.example"}]}}]}`
	// a payload that names the right envelope and signature but carries a name and a date of the sender's choice
	forgedRecipient = `<RecipientStatuses><RecipientStatus><Signed>1999-01-01T00:00:00</Signed><Status>Completed</Status><ClientUserId>s1</ClientUserId>` +
		`<TabStatuses><TabStatus><TabLabel>full_name</TabLabel><TabValue>Forged Name</TabValue></TabStatus></TabStatuses></RecipientStatus></RecipientStatuses>`
)

// docuSignReports stands in for DocuSign's answer about the signers of envelope e1 and counts the lookups
func docuSignReports(t *testing.T, answer string, err error) *int {
	t.Helper()
	return docuSignAnswers(t, answer, err, confirmationAttempts)
}

// docuSignAnswers fails the first lookups with err, as many as failures says, and answers the next ones
func docuSignAnswers(t *testing.T, answer string, err error, failures int) *int {
	t.Helper()
	var response envelopeSignersResponse
	if answer != "" {
		require.NoError(t, json.Unmarshal([]byte(answer), &response))
	}
	previousLookup, previousPause := envelopeSigners, confirmationPause
	t.Cleanup(func() { envelopeSigners, confirmationPause = previousLookup, previousPause })
	lookups := 0
	envelopeSigners = func(_ *service, _ context.Context, envelopeID string) ([]envelopeSigner, error) {
		assert.Equal(t, "e1", envelopeID)
		lookups++
		if err != nil && lookups <= failures {
			return nil, err
		}
		return response.Signers, nil
	}
	confirmationPause = 0
	return &lookups
}

var individualRoutes = map[string]func(svc *service, payload []byte) error{
	"github": func(svc *service, payload []byte) error {
		return svc.SignedIndividualCallbackGithub(context.Background(), payload, "seven", "1", "42")
	},
	"gitlab": func(svc *service, payload []byte) error {
		return svc.SignedIndividualCallbackGitlab(context.Background(), payload, "u1", "o1", "r1", "mr1")
	},
	"gerrit": func(svc *service, payload []byte) error {
		return svc.SignedIndividualCallbackGerrit(context.Background(), payload, "u1")
	},
}

func individualSignature(ctrl *gomock.Controller, signed bool, row *signatures.ItemSignature) *mock_signatures.MockSignatureService {
	signatureService := mock_signatures.NewMockSignatureService(ctrl)
	signatureService.EXPECT().GetSignature(gomock.Any(), "s1").Return(&v1Models.Signature{SignatureID: "s1", ProjectID: "group-a", SignatureReferenceID: "u1", SignatureSigned: signed}, nil)
	signatureService.EXPECT().GetItemSignature(gomock.Any(), "s1").Return(row, nil).MinTimes(1)
	return signatureService
}

func corporateCallbackService(t *testing.T, signatureService signatures.SignatureService, userService users.Service) *service {
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	companyRepo := mock_company.NewMockIRepository(ctrl)
	companyRepo.EXPECT().GetCompany(gomock.Any(), "c1").Return(&v1Models.Company{CompanyID: "c1"}, nil)
	return &service{claGroupService: &callbackGroups{group: &v1Models.ClaGroup{ProjectID: "group-a"}}, companyRepo: companyRepo, signatureService: signatureService, userService: userService}
}

func corporateSignature(ctrl *gomock.Controller, row *signatures.ItemSignature) *mock_signatures.MockSignatureService {
	signatureService := mock_signatures.NewMockSignatureService(ctrl)
	signatureService.EXPECT().GetSignature(gomock.Any(), "s1").Return(&v1Models.Signature{SignatureID: "s1", ProjectID: "group-a", SignatureReferenceType: "company", SignatureReferenceID: "c1"}, nil)
	signatureService.EXPECT().GetItemSignature(gomock.Any(), "s1").Return(row, nil).MinTimes(1)
	return signatureService
}

func corporateRow() *signatures.ItemSignature {
	return &signatures.ItemSignature{SignatureID: "s1", SignatureProjectID: "group-a", SignatureType: "ccla", SignatureReferenceType: "company", SignatureReferenceID: "c1", SignatureEnvelopeID: "e1"}
}

// lfx-self-serve-ops#1663: the routes take no token, so a payload with the right envelope id is applied only once DocuSign confirms it
func TestACompletionThatDocuSignDoesNotConfirmChangesNothing(t *testing.T) {
	payload := envelopeXML(recipientStatuses(DocusignCompleted), envelopeDocumentStatuses)
	corporatePayload := []byte(strings.Replace(string(payload), "<EnvelopeID>e1</EnvelopeID>", "<EnvelopeID>e1</EnvelopeID><Status>Completed</Status>", 1))
	unavailable := errors.New("docusign unavailable")
	answers := map[string]struct {
		answer  string
		err     error
		lookups int
	}{
		"the signer has not completed": {answer: `{"signers":[{"clientUserId":"s1","status":"sent"}]}`, lookups: 1},
		"another signer completed":     {answer: `{"signers":[{"clientUserId":"s2","status":"completed"}]}`, lookups: 1},
		"no signer":                    {answer: `{"signers":[]}`, lookups: 1},
		"DocuSign cannot be asked":     {err: unavailable, lookups: confirmationAttempts},
	}
	for name, tc := range answers {
		// nothing can follow the lookup: the signature service accepts no write and the service has nothing to send or upload with
		for route, call := range individualRoutes {
			t.Run(route+" "+name, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				defer ctrl.Finish()
				lookups := docuSignReports(t, tc.answer, tc.err)
				err := call(&service{signatureService: individualSignature(ctrl, false, &signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e1"})}, payload)
				assert.True(t, errors.Is(err, tc.err), "an unconfirmed completion is ignored, a failed lookup is the callback's error: %v", err)
				assert.Equal(t, tc.lookups, *lookups)
			})
		}
		t.Run("corporate "+name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			lookups := docuSignReports(t, tc.answer, tc.err)
			err := corporateCallbackService(t, corporateSignature(ctrl, corporateRow()), nil).SignedCorporateCallback(context.Background(), corporatePayload, "c1", "group-a")
			assert.True(t, errors.Is(err, tc.err), "%v", err)
			assert.Equal(t, tc.lookups, *lookups)
		})
	}
}

func TestAConfirmedCompletionIsRecordedFromDocuSignsAnswer(t *testing.T) {
	payload := envelopeXML(forgedRecipient, envelopeDocumentStatuses)
	stop := errors.New("stop after the signature update")
	for route, call := range individualRoutes {
		t.Run(route, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			lookups := docuSignReports(t, docuSignCompleted, nil)
			signatureService := individualSignature(ctrl, false, &signatures.ItemSignature{SignatureID: "s1", SignatureType: "cla", SignatureReferenceType: "user", SignatureEnvelopeID: "e1"})
			signatureService.EXPECT().UpdateSignature(gomock.Any(), "s1", gomock.Any()).DoAndReturn(func(_ context.Context, _ string, updates map[string]interface{}) error {
				assert.Equal(t, true, updates["signature_signed"])
				assert.Equal(t, "Jane Signer", updates["user_docusign_name"])
				assert.Equal(t, docuSignSignedAt, updates["user_docusign_date_signed"])
				assert.Equal(t, string(payload), updates["user_docusign_raw_xml"])
				return stop
			})
			assert.True(t, errors.Is(call(&service{signatureService: signatureService}, payload), stop))
			assert.Equal(t, 1, *lookups)
		})
	}
	t.Run("corporate", func(t *testing.T) {
		corporatePayload := []byte(strings.Replace(string(payload), "<EnvelopeID>e1</EnvelopeID>", "<EnvelopeID>e1</EnvelopeID><Status>Completed</Status>", 1))
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		docuSignReports(t, docuSignCompleted, nil)
		signatureService := corporateSignature(ctrl, corporateRow())
		signatureService.EXPECT().UpdateSignature(gomock.Any(), "s1", gomock.Any()).DoAndReturn(func(_ context.Context, _ string, updates map[string]interface{}) error {
			assert.Equal(t, true, updates["signature_signed"])
			assert.Equal(t, docuSignSignedAt, updates["user_docusign_date_signed"])
			return stop
		})
		err := corporateCallbackService(t, signatureService, nil).SignedCorporateCallback(context.Background(), corporatePayload, "c1", "group-a")
		assert.True(t, errors.Is(err, stop), "%v", err)
	})
	t.Run("corporate signatory who signs from the e-mail", func(t *testing.T) {
		byCompany := envelopeXML(`<RecipientStatuses><RecipientStatus><Status>Completed</Status></RecipientStatus></RecipientStatuses>`, envelopeDocumentStatuses)
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		docuSignReports(t, `{"signers":[{"status":"completed","signedDateTime":"`+docuSignSignedAt+`"}]}`, nil)
		signatureService := mock_signatures.NewMockSignatureService(ctrl)
		signatureService.EXPECT().GetCorporateSignature(gomock.Any(), "group-a", "c1", gomock.Any(), gomock.Any()).Return(&v1Models.Signature{SignatureID: "s1", ProjectID: "group-a", SignatureReferenceType: "user", SignatureReferenceID: "u1"}, nil)
		signatureService.EXPECT().GetItemSignature(gomock.Any(), "s1").Return(&signatures.ItemSignature{SignatureID: "s1", SignatureProjectID: "group-a", SignatureReferenceType: "user", SignatureReferenceID: "u1", SignatureUserCompanyID: "c1", SignatureEnvelopeID: "e1"}, nil).Times(2)
		userLookup := errors.New("stop at the user lookup")
		err := corporateCallbackService(t, signatureService, &callbackUsers{err: userLookup}).SignedCorporateCallback(context.Background(), byCompany, "c1", "group-a")
		assert.True(t, errors.Is(err, userLookup), "%v", err)
	})
}

func TestAFailedDocuSignLookupIsTriedAgain(t *testing.T) {
	lookups := docuSignAnswers(t, docuSignCompleted, errors.New("docusign unavailable"), 1)
	signer, err := (&service{}).confirmedSigner(context.Background(), nil, "s1", "e1")
	require.NoError(t, err)
	require.NotNil(t, signer)
	assert.Equal(t, docuSignSignedAt, signer.SignedDateTime)
	assert.Equal(t, 2, *lookups)
}

func TestOnlyALookupThatCanSucceedIsTriedAgain(t *testing.T) {
	for status, want := range map[int]int{http.StatusNotFound: 1, http.StatusUnauthorized: 1, http.StatusTooManyRequests: confirmationAttempts, http.StatusBadGateway: confirmationAttempts} {
		lookups := docuSignReports(t, "", envelopeSignersStatus(status))
		signer, err := (&service{}).confirmedSigner(context.Background(), nil, "s1", "e1")
		assert.Nil(t, signer)
		assert.ErrorIs(t, err, envelopeSignersStatus(status))
		assert.Equalf(t, want, *lookups, "status %d", status)
	}

	lookups := docuSignReports(t, "", errors.New("connection reset"))
	confirmationPause = time.Hour
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := (&service{}).confirmedSigner(cancelled, nil, "s1", "e1")
	assert.ErrorIs(t, err, context.Canceled, "a cancelled request does not wait for another try")
	assert.Equal(t, 1, *lookups)
}

func TestARepeatedCompletionDoesNotRewriteASignedRow(t *testing.T) {
	payload := envelopeXML(forgedRecipient, envelopeDocumentStatuses)
	recorded := func(envelope string) string {
		return strings.Replace(string(payload), "<EnvelopeID>e1</EnvelopeID>", "<EnvelopeID>"+envelope+"</EnvelopeID>", 1)
	}
	var notANumber *strconv.NumError
	// the steps after the update still run in every case; the first of them fails on the installation id
	for name, tc := range map[string]struct {
		row     *signatures.ItemSignature
		rewrite bool
	}{
		"the row records this envelope":             {&signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e1", SignatureSigned: true, UserDocusignRawXML: recorded("e1")}, false},
		"a signed row without a stored callback":    {&signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e1", SignatureSigned: true}, false},
		"the row records an earlier envelope":       {&signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e1", SignatureSigned: true, UserDocusignRawXML: recorded("e0")}, true},
		"an unsigned row with an earlier callback":  {&signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e1", UserDocusignRawXML: recorded("e1")}, true},
		"an unsigned row without a stored callback": {&signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e1"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			docuSignReports(t, docuSignCompleted, nil)
			signatureService := individualSignature(ctrl, tc.row.SignatureSigned, tc.row)
			if tc.rewrite {
				signatureService.EXPECT().UpdateSignature(gomock.Any(), "s1", gomock.Any()).DoAndReturn(func(_ context.Context, _ string, updates map[string]interface{}) error {
					assert.Equal(t, docuSignSignedAt, updates["user_docusign_date_signed"])
					return nil
				})
			}
			err := individualRoutes["github"](&service{signatureService: signatureService, userService: &callbackUsers{err: errors.New("no user")}}, payload)
			assert.True(t, errors.As(err, &notANumber), "%v", err)
		})
	}
	assert.Equal(t, "e1", recordedEnvelope(recorded("e1")))
	assert.Empty(t, recordedEnvelope("not xml"))
}

// a signing request can put a new envelope on the row while DocuSign is asked about the old one
func TestACompletionIsNotRecordedWhenTheRowHasANewEnvelope(t *testing.T) {
	payload := envelopeXML(recipientStatuses(DocusignCompleted), envelopeDocumentStatuses)
	for route, call := range individualRoutes {
		t.Run(route, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			docuSignReports(t, docuSignCompleted, nil)
			signatureService := mock_signatures.NewMockSignatureService(ctrl)
			signatureService.EXPECT().GetSignature(gomock.Any(), "s1").Return(&v1Models.Signature{SignatureID: "s1", ProjectID: "group-a"}, nil)
			gomock.InOrder(
				signatureService.EXPECT().GetItemSignature(gomock.Any(), "s1").Return(&signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e1"}, nil),
				signatureService.EXPECT().GetItemSignature(gomock.Any(), "s1").Return(&signatures.ItemSignature{SignatureID: "s1", SignatureEnvelopeID: "e2"}, nil),
			)
			assert.NoError(t, call(&service{signatureService: signatureService}, payload))
		})
	}
	t.Run("corporate", func(t *testing.T) {
		corporatePayload := []byte(strings.Replace(string(payload), "<EnvelopeID>e1</EnvelopeID>", "<EnvelopeID>e1</EnvelopeID><Status>Completed</Status>", 1))
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		lookups := docuSignReports(t, docuSignCompleted, nil)
		replaced := corporateRow()
		replaced.SignatureEnvelopeID = "e2"
		signatureService := mock_signatures.NewMockSignatureService(ctrl)
		signatureService.EXPECT().GetSignature(gomock.Any(), "s1").Return(&v1Models.Signature{SignatureID: "s1", ProjectID: "group-a", SignatureReferenceType: "company", SignatureReferenceID: "c1"}, nil)
		gomock.InOrder(
			signatureService.EXPECT().GetItemSignature(gomock.Any(), "s1").Return(corporateRow(), nil),
			signatureService.EXPECT().GetItemSignature(gomock.Any(), "s1").Return(replaced, nil),
		)
		assert.NoError(t, corporateCallbackService(t, signatureService, nil).SignedCorporateCallback(context.Background(), corporatePayload, "c1", "group-a"))
		assert.Equal(t, 1, *lookups)
	})
}

func TestCallbackRoutesRefuseRowsOfTheOtherKind(t *testing.T) {
	payload := envelopeXML(recipientStatuses(DocusignCompleted), envelopeDocumentStatuses)
	corporateRows := map[string]*signatures.ItemSignature{
		"company row": {SignatureID: "s1", SignatureReferenceType: "company", SignatureEnvelopeID: "e1"},
		"ccla row":    {SignatureID: "s1", SignatureType: "ccla", SignatureEnvelopeID: "e1"},
	}
	for route, call := range individualRoutes {
		for name, row := range corporateRows {
			t.Run(route+" "+name, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				defer ctrl.Finish()
				lookups := docuSignReports(t, docuSignCompleted, nil)
				assert.NoError(t, call(&service{signatureService: individualSignature(ctrl, false, row)}, payload))
				assert.Zero(t, *lookups)
			})
		}
	}
	t.Run("corporate route and an individual row", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		lookups := docuSignReports(t, docuSignCompleted, nil)
		individual := &signatures.ItemSignature{SignatureID: "s1", SignatureProjectID: "group-a", SignatureType: "cla", SignatureReferenceType: "user", SignatureReferenceID: "u1", SignatureEnvelopeID: "e1"}
		assert.NoError(t, corporateCallbackService(t, corporateSignature(ctrl, individual), nil).SignedCorporateCallback(context.Background(), payload, "c1", "group-a"))
		assert.Zero(t, *lookups)
	})
}

func TestCompletedSigner(t *testing.T) {
	signers := []envelopeSigner{{ClientUserID: "s2", Status: "completed"}, {ClientUserID: "s1", Status: "delivered"}}
	assert.Nil(t, completedSigner(signers, "s1"))
	assert.Nil(t, completedSigner(nil, "s1"))
	assert.Nil(t, completedSigner([]envelopeSigner{{Status: "declined"}}, "s1"))

	signers = append(signers, envelopeSigner{ClientUserID: "s1", Status: "completed", SignedDateTime: docuSignSignedAt})
	signer := completedSigner(signers, "s1")
	require.NotNil(t, signer)
	assert.Equal(t, docuSignSignedAt, signer.SignedDateTime)

	assert.NotNil(t, completedSigner([]envelopeSigner{{Status: "Completed"}}, "s1"), "an e-mailed signatory has no client user id")
}

func TestGetEnvelopeSignersAsksDocuSignForTheSignersWithTheirTabs(t *testing.T) {
	transport := setupRowlessSigningHTTP(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	svc := &service{docsignPrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))}
	status := http.StatusOK
	var asked *http.Request
	tokenRequestHasDeadline := false
	rowlessSwitch.set(directCLATransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == rowlessDocuSignHost && r.URL.Path == oauthEndpoint {
			_, tokenRequestHasDeadline = r.Context().Deadline()
		}
		if r.URL.Host == rowlessDocuSignHost && r.URL.Path == rowlessEnvelopes+"/e1/recipients" {
			asked = r
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(docuSignCompleted)), Request: r}, nil
		}
		return transport.RoundTrip(r)
	}))

	signers, err := svc.getEnvelopeSigners(context.Background(), "e1")
	require.NoError(t, err)
	require.NotNil(t, asked)
	assert.Equal(t, http.MethodGet, asked.Method)
	assert.Equal(t, "true", asked.URL.Query().Get("include_tabs"))
	assert.Equal(t, "Bearer unit-test-docusign-token", asked.Header.Get("Authorization"))
	assert.True(t, tokenRequestHasDeadline, "the token request runs under the lookup's deadline")
	_, lookupHasDeadline := asked.Context().Deadline()
	assert.True(t, lookupHasDeadline)
	require.Len(t, signers, 1)
	assert.Equal(t, "s1", signers[0].ClientUserID)
	assert.Equal(t, "completed", signers[0].Status)
	assert.Equal(t, docuSignSignedAt, signers[0].SignedDateTime)
	assert.Equal(t, "Jane Signer", signers[0].fullName())

	status = http.StatusNotFound
	_, err = svc.getEnvelopeSigners(context.Background(), "e1")
	assert.ErrorContains(t, err, "status code: 404")
}
