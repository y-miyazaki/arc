package resources

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/y-miyazaki/arc/internal/aws/helpers"
)

// Route53Collector collects Route53 resources.
// It uses dependency injection to manage Route53 clients.
// Route53 is a global service - only processes from us-east-1 to avoid duplicates.
type Route53Collector struct {
	client       *route53.Client
	nameResolver *helpers.NameResolver //nolint:unused // Reserved for future resource name resolution
}

// NewRoute53Collector creates a new Route53 collector with a global client.
// This constructor follows the standard naming convention for dependency injection:
// New<ServiceName>Collector(cfg *aws.Config, regions []string, nameResolver *helpers.NameResolver) (*<ServiceName>Collector, error)
//
// Parameters:
//   - cfg: AWS configuration with credentials
//   - regions: List of AWS regions (only us-east-1 will be used for global service)
//   - nameResolver: Shared NameResolver instance for resource name resolution
//
// Returns:
//   - *Route53Collector: Initialized collector with global client and name resolver
//   - error: Error if client creation fails
func NewRoute53Collector(cfg *aws.Config, regions []string, nameResolver *helpers.NameResolver) (*Route53Collector, error) {
	// Route53 is a global service, create a single client
	_ = regions // unused parameter
	client := route53.NewFromConfig(*cfg)

	return &Route53Collector{
		client:       client,
		nameResolver: nameResolver,
	}, nil
}

// Collect collects Route53 resources for the specified region.
// Route53 is a global service - only processes from us-east-1 to avoid duplicates.
func (c *Route53Collector) Collect(ctx context.Context, region string) ([]Resource, error) {
	// Route53 is a global service, only process from us-east-1 to avoid duplicates.
	if region != "us-east-1" {
		return nil, nil
	}

	var failures collectFailures
	var resources []Resource

	// List Hosted Zones
	paginator := route53.NewListHostedZonesPaginator(c.client, &route53.ListHostedZonesInput{})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return resources, failures.Wrap(fmt.Errorf("failed to list hosted zones: %w", err))
		}

		for i := range page.HostedZones {
			zone := &page.HostedZones[i]
			// Zone ID usually comes with /hostedzone/ prefix, remove it for cleaner output.
			zoneID := strings.TrimPrefix(helpers.StringValue(zone.Id), "/hostedzone/")
			zoneName := helpers.StringValue(zone.Name)
			zoneType := "Public"
			if zone.Config != nil && zone.Config.PrivateZone {
				zoneType = "Private"
			}
			// Zone comment
			var zoneComment *string
			if zone.Config != nil {
				zoneComment = zone.Config.Comment
			}
			// Add HostedZone resource
			resources = append(resources, NewResource(&ResourceInput{
				Category:     "route53",
				SubCategory1: "HostedZone",
				Name:         zoneName,
				Region:       "Global",
				RawData: map[string]any{
					"ID":          zoneID,
					"Type":        zoneType,
					"Comment":     zoneComment,
					"RecordCount": zone.ResourceRecordSetCount,
				},
			}))

			// List Resource Record Sets for the zone
			recordPaginator := route53.NewListResourceRecordSetsPaginator(c.client, &route53.ListResourceRecordSetsInput{
				HostedZoneId: zone.Id,
			})
			var recordPage *route53.ListResourceRecordSetsOutput
			for recordPaginator.HasMorePages() {
				recordPage, err = recordPaginator.NextPage(ctx)
				failures.add("ListResourceRecordSets", err)
				if err != nil {
					// Keep the zones collected so far; a failed NextPage does not advance, so retrying would loop forever
					break
				}

				for i := range recordPage.ResourceRecordSets {
					record := &recordPage.ResourceRecordSets[i]
					ttl := record.TTL

					// Handle Alias targets vs regular values
					var values []string
					if record.AliasTarget != nil {
						values = append(values, helpers.StringValue(record.AliasTarget.DNSName))
					} else {
						for j := range record.ResourceRecords {
							rr := &record.ResourceRecords[j]
							values = append(values, helpers.StringValue(rr.Value))
						}
					}

					// Add RecordSet resource
					resources = append(resources, NewResource(&ResourceInput{
						Category:     "route53",
						SubCategory1: "",
						SubCategory2: "RecordSet",
						Name:         record.Name,
						Region:       "Global",
						RawData: map[string]any{
							"ID":         zoneID, // Use ZoneID for grouping context
							"TTL":        ttl,
							"RecordType": record.Type,
							"Value":      values,
						},
					}))
				}
			}
		}
	}

	return resources, failures.Wrap(nil)
}

// GetColumns returns the CSV columns for the collector.
func (*Route53Collector) GetColumns() []Column {
	return []Column{
		{Header: "Category", Value: func(r Resource) string { return r.Category }},
		{Header: "SubCategory1", Value: func(r Resource) string { return r.SubCategory1 }},
		{Header: "SubCategory2", Value: func(r Resource) string { return r.SubCategory2 }},
		{Header: "Name", Value: func(r Resource) string { return r.Name }},
		{Header: "Region", Value: func(r Resource) string { return r.Region }},
		rawDataColumn("ID"),
		rawDataColumn("Type"),
		rawDataColumn("Comment"),
		rawDataColumn("TTL"),
		rawDataColumn("RecordType"),
		rawDataColumn("Value"),
		rawDataColumn("RecordCount"),
	}
}

// Name returns the resource name of the collector.
func (*Route53Collector) Name() string {
	return "route53"
}

// ShouldSort returns whether the collected resources should be sorted.
func (*Route53Collector) ShouldSort() bool {
	return false
}
