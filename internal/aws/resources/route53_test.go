package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/y-miyazaki/arc/internal/aws/helpers"
)

func TestNewRoute53Collector(t *testing.T) {
	t.Parallel()

	cfg := &aws.Config{
		Region: "us-east-1",
	}

	tests := []struct {
		name    string
		regions []string
		wantLen int
	}{
		{name: "creates clients for each region", regions: []string{"us-east-1", "eu-west-1"}, wantLen: 2},
		{name: "empty regions", regions: []string{}, wantLen: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			nameResolver, err := helpers.NewNameResolver(cfg, tt.regions)
			require.NoError(t, err)

			collector, err := NewRoute53Collector(cfg, tt.regions, nameResolver)
			require.NoError(t, err)
			require.NotNil(t, collector)
			assert.NotNil(t, collector.client)
			assert.NotNil(t, collector.nameResolver)
		})
	}
}

func TestRoute53Collector_Basic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		wantName string
		wantSort bool
	}{
		{name: "reports name and sort", wantName: "route53", wantSort: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			collector := &Route53Collector{
				client: &route53.Client{},
			}
			assert.Equal(t, tt.wantName, collector.Name())
			assert.Equal(t, tt.wantSort, collector.ShouldSort())
		})
	}
}

func TestRoute53Collector_GetColumns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		resource    Resource
		wantHeaders []string
		wantValues  []string
	}{
		{
			name: "headers and sample values",
			resource: Resource{
				Category:     "Networking",
				SubCategory1: "Route53",
				SubCategory2: "Record",
				Name:         "example.com",
				Region:       "us-east-1",
				RawData: map[string]any{
					"ID":          "Z123456789",
					"Type":        "Hosted Zone",
					"Comment":     "Test zone",
					"TTL":         "300",
					"RecordType":  "A",
					"Value":       "192.168.1.1",
					"RecordCount": "1",
				},
			},
			wantHeaders: []string{
				"Category", "SubCategory1", "SubCategory2", "Name", "Region", "ID",
				"Type", "Comment", "TTL", "RecordType", "Value", "RecordCount",
			},
			wantValues: []string{
				"Networking", "Route53", "Record", "example.com", "us-east-1", "Z123456789",
				"Hosted Zone", "Test zone", "300", "A", "192.168.1.1", "1",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			collector := &Route53Collector{}
			columns := collector.GetColumns()
			require.Len(t, columns, len(tt.wantHeaders))
			for i, column := range columns {
				assert.Equal(t, tt.wantHeaders[i], column.Header)
				assert.Equal(t, tt.wantValues[i], column.Value(tt.resource), "Column %d (%s) value mismatch", i, column.Header)
			}
		})
	}
}

func TestRoute53Collector_Collect_RecordSetErrorStops(t *testing.T) {
	t.Parallel()

	var recordCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		if !strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), "/rrset") {
			_, _ = w.Write([]byte(`<ListHostedZonesResponse><HostedZones><HostedZone><Id>/hostedzone/Z1</Id><Name>example.com.</Name><CallerReference>ref</CallerReference></HostedZone></HostedZones><IsTruncated>false</IsTruncated><MaxItems>100</MaxItems></ListHostedZonesResponse>`))
			return
		}
		// Only the first call fails, so a retrying loop ends and shows up in the call count
		if recordCalls.Add(1) == 1 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<ErrorResponse><Error><Code>AccessDenied</Code></Error></ErrorResponse>`))
			return
		}
		_, _ = w.Write([]byte(`<ListResourceRecordSetsResponse><ResourceRecordSets></ResourceRecordSets><IsTruncated>false</IsTruncated><MaxItems>100</MaxItems></ListResourceRecordSetsResponse>`))
	}))
	defer server.Close()

	collector := &Route53Collector{client: route53.New(route53.Options{
		Region:           "us-east-1",
		Credentials:      aws.AnonymousCredentials{},
		HTTPClient:       server.Client(),
		BaseEndpoint:     aws.String(server.URL),
		RetryMaxAttempts: 1,
	})}

	resources, err := collector.Collect(context.Background(), "us-east-1")

	require.ErrorContains(t, err, "ListResourceRecordSets failed")
	assert.Len(t, resources, 1)
	assert.Equal(t, int32(1), recordCalls.Load())
}
