package resources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/smithy-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/y-miyazaki/arc/internal/aws/helpers"
)

func TestCollectFailures(t *testing.T) {
	t.Parallel()

	denied := &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not authorized"}

	tests := []struct {
		name     string
		err      error
		expected []string
		wantErr  bool
	}{
		{name: "nil is ignored"},
		{name: "access denied is recorded", err: denied, wantErr: true},
		{name: "wrapped access denied is recorded", err: fmt.Errorf("wrap: %w", denied), wantErr: true},
		{name: "expected code is ignored", err: denied, expected: []string{"AccessDeniedException"}},
		{name: "non API error is recorded", err: errors.New("dial tcp: not found"), wantErr: true},
		{name: "not found is ignored", err: &smithy.GenericAPIError{Code: "ResourceNotFoundException"}},
		{name: "unset bucket tags are ignored", err: &smithy.GenericAPIError{Code: "NoSuchTagSet"}},
		{name: "unset web ACL logging is ignored", err: &smithy.GenericAPIError{Code: "WAFNonexistentItemException"}},
		{name: "deleted activity is ignored", err: &smithy.GenericAPIError{Code: "ActivityDoesNotExist"}},
		{name: "deleted stack is ignored", err: &smithy.GenericAPIError{Code: "ValidationError", Message: "Stack with id x does not exist"}},
		{name: "other validation error is recorded", err: &smithy.GenericAPIError{Code: "ValidationError", Message: "invalid"}, wantErr: true},
		{name: "access denied that mentions a missing resource is recorded", err: &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not authorized because the resource does not exist in this Region"}, wantErr: true},
		{name: "deleted task definition is ignored", err: &smithy.GenericAPIError{Code: "ClientException", Message: "Unable to describe task definition."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var failures collectFailures
			failures.add("Describe", tt.err, tt.expected...)

			if !tt.wantErr {
				require.NoError(t, failures.Wrap(nil))
				return
			}
			require.ErrorIs(t, failures.Wrap(nil), tt.err)
		})
	}
}

func TestCollectFailures_GroupsByOperation(t *testing.T) {
	t.Parallel()

	first := errors.New("first")
	var failures collectFailures
	failures.add("GetB", first)
	failures.add("GetB", errors.New("second"))
	failures.add("GetA", errors.New("third"))

	require.EqualError(t, failures.Wrap(nil), "GetA failed (1 calls), first error: third\nGetB failed (2 calls), first error: first")
	require.ErrorIs(t, failures.Wrap(nil), first)
}

var (
	errTestRecorded = errors.New("recorded")
	errTestStop     = errors.New("stop")
)

func TestCollectFailures_WrapJoinsStoppingError(t *testing.T) {
	t.Parallel()

	var failures collectFailures
	require.EqualError(t, failures.Wrap(errTestStop), "stop")

	failures.add("GetA", errTestRecorded)
	err := failures.Wrap(errTestStop)
	require.EqualError(t, err, "GetA failed (1 calls), first error: recorded\nstop")
	require.ErrorIs(t, err, errTestRecorded)
	require.ErrorIs(t, err, errTestStop)
}

// httpClientFunc answers the HTTP requests of an AWS client without a server.
type httpClientFunc func(*http.Request) (*http.Response, error)

func (f httpClientFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

// newJSONTargetConfig returns an AWS config whose calls are answered by X-Amz-Target.
// A target without a response fails with AccessDeniedException.
func newJSONTargetConfig(t *testing.T, responses map[string]string) aws.Config {
	t.Helper()
	return aws.Config{
		Region:      "us-east-1",
		Credentials: aws.AnonymousCredentials{},
		HTTPClient: httpClientFunc(func(r *http.Request) (*http.Response, error) {
			status := http.StatusOK
			body, ok := responses[r.Header.Get("X-Amz-Target")]
			if !ok {
				status = http.StatusBadRequest
				body = `{"__type":"AccessDeniedException","message":"not authorized"}`
			}
			return &http.Response{
				StatusCode: status,
				Header:     http.Header{"Content-Type": []string{"application/x-amz-json-1.1"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    r,
			}, nil
		}),
		RetryMaxAttempts: 1,
	}
}

func TestCloudWatchLogsCollector_Collect_FilterErrorsKeepLogGroups(t *testing.T) {
	t.Parallel()

	cfg := newJSONTargetConfig(t, map[string]string{
		"TrentService.ListKeys":               `{"Keys":[]}`,
		"TrentService.ListAliases":            `{"Aliases":[]}`,
		"Logs_20140328.DescribeLogGroups":     `{"logGroups":[{"logGroupName":"a"},{"logGroupName":"b","logGroupClass":"STANDARD"},{"logGroupName":"c","logGroupClass":"INFREQUENT_ACCESS"}]}`,
		"Logs_20140328.DescribeMetricFilters": `{"metricFilters":[{"filterName":"m"}]}`,
	})
	nameResolver, err := helpers.NewNameResolver(&cfg, []string{"us-east-1"})
	require.NoError(t, err)
	collector, err := NewCloudWatchLogsCollector(&cfg, []string{"us-east-1"}, nameResolver)
	require.NoError(t, err)

	// The denied subscription filters used to be retried forever
	got, err := collector.Collect(context.Background(), "us-east-1")

	require.ErrorContains(t, err, "DescribeSubscriptionFilters failed (2 calls)")
	require.NotContains(t, err.Error(), "DescribeMetricFilters")
	assert.Len(t, got, 3)
}

func TestSecretsManagerCollector_Collect_DeniedSecretValueIsNotAFailure(t *testing.T) {
	t.Parallel()

	cfg := newJSONTargetConfig(t, map[string]string{
		"TrentService.ListKeys":      `{"Keys":[]}`,
		"TrentService.ListAliases":   `{"Aliases":[]}`,
		"secretsmanager.ListSecrets": `{"SecretList":[{"ARN":"arn:a","Name":"a"}]}`,
	})
	nameResolver, err := helpers.NewNameResolver(&cfg, []string{"us-east-1"})
	require.NoError(t, err)
	collector, err := NewSecretsManagerCollector(&cfg, []string{"us-east-1"}, nameResolver)
	require.NoError(t, err)

	got, err := collector.Collect(context.Background(), "us-east-1")

	require.NoError(t, err)
	assert.Len(t, got, 1)
}

func TestKinesisCollector_Collect_LaterListErrorKeepsStreams(t *testing.T) {
	t.Parallel()

	cfg := newJSONTargetConfig(t, map[string]string{
		"Kinesis_20131202.ListStreams":    `{"StreamNames":["a"],"HasMoreStreams":false}`,
		"Kinesis_20131202.DescribeStream": `{"StreamDescription":{"StreamName":"a","StreamStatus":"ACTIVE","Shards":[],"HasMoreShards":false}}`,
	})
	collector, err := NewKinesisCollector(&cfg, []string{"us-east-1"}, nil)
	require.NoError(t, err)

	got, err := collector.Collect(context.Background(), "us-east-1")

	require.ErrorContains(t, err, "failed to list delivery streams")
	assert.Len(t, got, 1)
}

// newRESTConfig returns an AWS config whose calls are answered by handler.
func newRESTConfig(t *testing.T, handler http.HandlerFunc) aws.Config {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return aws.Config{
		Region:           "us-east-1",
		Credentials:      aws.AnonymousCredentials{},
		HTTPClient:       server.Client(),
		BaseEndpoint:     aws.String(server.URL),
		RetryMaxAttempts: 1,
	}
}

func TestEventBridgeCollector_Collect_ScheduleInCustomGroup(t *testing.T) {
	t.Parallel()

	cfg := newRESTConfig(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Header.Get("X-Amz-Target") == "AWSEvents.ListRules":
			_, _ = w.Write([]byte(`{"Rules":[]}`))
		case r.URL.Path == "/schedules":
			_, _ = w.Write([]byte(`{"Schedules":[{"Name":"s","GroupName":"custom"}]}`))
		case r.URL.Path == "/schedules/s" && r.URL.Query().Get("groupName") == "custom":
			_, _ = w.Write([]byte(`{"Name":"s","GroupName":"custom"}`))
		default:
			w.Header().Set("X-Amzn-Errortype", "ResourceNotFoundException")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"Message":"not found"}`))
		}
	})
	collector, err := NewEventBridgeCollector(&cfg, []string{"us-east-1"}, nil)
	require.NoError(t, err)

	got, err := collector.Collect(context.Background(), "us-east-1")

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "s", got[0].Name)
}

func TestQuickSightCollector_Collect_Subscription(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		subscription string // error code of DescribeAccountSubscription
		wantErr      bool
	}{
		{name: "no subscription is not a failure", subscription: "ResourceNotFoundException"},
		{name: "denied subscription check leaves it to the list calls", subscription: "AccessDeniedException", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := newRESTConfig(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" {
					w.Header().Set("Content-Type", "text/xml")
					_, _ = w.Write([]byte(`<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`))
					return
				}
				code := "AccessDeniedException"
				if strings.HasPrefix(r.URL.Path, "/account/") {
					code = tt.subscription
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Amzn-Errortype", code)
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"Message":"error"}`))
			})
			collector, err := NewQuickSightCollector(&cfg, []string{"us-east-1"}, nil)
			require.NoError(t, err)

			got, err := collector.Collect(context.Background(), "us-east-1")

			assert.Empty(t, got)
			assert.Equal(t, tt.wantErr, err != nil)
		})
	}
}
