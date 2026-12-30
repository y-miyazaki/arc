package resources

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	logstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/y-miyazaki/arc/internal/aws/helpers"
)

// CloudWatchLogsCollector collects CloudWatch Logs resources.
// It uses dependency injection to manage CloudWatch Logs clients for multiple regions.
type CloudWatchLogsCollector struct {
	clients      map[string]*cloudwatchlogs.Client
	nameResolver *helpers.NameResolver //nolint:unused // Reserved for future resource name resolution
}

// NewCloudWatchLogsCollector creates a new CloudWatch Logs collector with clients for the specified regions.
// This constructor follows the standard naming convention for dependency injection:
// New<ServiceName>Collector(cfg *aws.Config, regions []string, nameResolver *helpers.NameResolver) (*<ServiceName>Collector, error)
//
// Parameters:
//   - cfg: AWS configuration with credentials
//   - regions: List of AWS regions to create CloudWatch Logs clients for
//   - nameResolver: Shared NameResolver instance for resource name resolution
//
// Returns:
//   - *CloudWatchLogsCollector: Initialized collector with regional clients and name resolver
//   - error: Error if client creation fails
func NewCloudWatchLogsCollector(cfg *aws.Config, regions []string, nameResolver *helpers.NameResolver) (*CloudWatchLogsCollector, error) {
	clients, err := helpers.CreateRegionalClients(cfg, regions, func(c *aws.Config, region string) *cloudwatchlogs.Client {
		return cloudwatchlogs.NewFromConfig(*c, func(o *cloudwatchlogs.Options) {
			o.Region = region
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create CloudWatch Logs clients: %w", err)
	}

	return &CloudWatchLogsCollector{
		clients:      clients,
		nameResolver: nameResolver,
	}, nil
}

// Collect collects CloudWatch Logs resources for the specified region.
// The collector must have been initialized with a client for this region.
func (c *CloudWatchLogsCollector) Collect(ctx context.Context, region string) ([]Resource, error) {
	svc, ok := c.clients[region]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoClientForRegion, region)
	}

	var failures collectFailures
	var resources []Resource

	// Get all KMS keys to resolve names efficiently
	kmsMap, err := c.nameResolver.GetAllKMSKeys(ctx, region)
	if err != nil {
		return resources, failures.Wrap(fmt.Errorf("failed to get KMS keys: %w", err))
	}

	paginator := cloudwatchlogs.NewDescribeLogGroupsPaginator(svc, &cloudwatchlogs.DescribeLogGroupsInput{})
	for paginator.HasMorePages() {
		page, pageErr := paginator.NextPage(ctx)
		if pageErr != nil {
			return resources, failures.Wrap(fmt.Errorf("failed to describe log groups: %w", pageErr))
		}

		for i := range page.LogGroups {
			lg := &page.LogGroups[i]
			var creationTime string
			if lg.CreationTime != nil {
				t := time.UnixMilli(*lg.CreationTime).UTC()
				creationTime = t.Format(time.RFC3339)
			}

			// Only the Standard class supports metric and subscription filters
			hasFilters := lg.LogGroupClass == "" || lg.LogGroupClass == logstypes.LogGroupClassStandard

			// Get metric filters for this log group
			var metricFilters []string
			metricFiltersPaginator := cloudwatchlogs.NewDescribeMetricFiltersPaginator(svc, &cloudwatchlogs.DescribeMetricFiltersInput{
				LogGroupName: lg.LogGroupName,
			})
			for hasFilters && metricFiltersPaginator.HasMorePages() {
				mfPage, mfErr := metricFiltersPaginator.NextPage(ctx)
				failures.add("DescribeMetricFilters", mfErr)
				if mfErr != nil {
					// A failed NextPage does not advance, so retrying would loop forever
					break
				}
				for j := range mfPage.MetricFilters {
					if mfPage.MetricFilters[j].FilterName != nil {
						metricFilters = append(metricFilters, *mfPage.MetricFilters[j].FilterName)
					}
				}
			}

			// Get subscription filters for this log group
			var subscriptionFilters []string
			subscriptionFiltersPaginator := cloudwatchlogs.NewDescribeSubscriptionFiltersPaginator(svc, &cloudwatchlogs.DescribeSubscriptionFiltersInput{
				LogGroupName: lg.LogGroupName,
			})
			for hasFilters && subscriptionFiltersPaginator.HasMorePages() {
				sfPage, sfErr := subscriptionFiltersPaginator.NextPage(ctx)
				failures.add("DescribeSubscriptionFilters", sfErr)
				if sfErr != nil {
					// A failed NextPage does not advance, so retrying would loop forever
					break
				}
				for j := range sfPage.SubscriptionFilters {
					if sfPage.SubscriptionFilters[j].FilterName != nil {
						subscriptionFilters = append(subscriptionFilters, *sfPage.SubscriptionFilters[j].FilterName)
					}
				}
			}

			resources = append(resources, NewResource(&ResourceInput{
				Category:     "cloudwatch",
				SubCategory1: "LogGroup",
				Name:         lg.LogGroupName,
				Region:       region,
				ARN:          lg.Arn,
				RawData: map[string]any{
					"RetentionInDays":     lg.RetentionInDays,
					"StoredBytes":         lg.StoredBytes,
					"MetricFilters":       metricFilters,
					"SubscriptionFilters": subscriptionFilters,
					"KmsKey":              helpers.ResolveNameFromMap(lg.KmsKeyId, kmsMap),
					"CreationTime":        creationTime,
				},
			}))
		}
	}

	return resources, failures.Wrap(nil)
}

// GetColumns returns the CSV columns for the collector.
func (*CloudWatchLogsCollector) GetColumns() []Column {
	return []Column{
		{Header: "Category", Value: func(r Resource) string { return r.Category }},
		{Header: "SubCategory1", Value: func(r Resource) string { return r.SubCategory1 }},
		{Header: "Name", Value: func(r Resource) string { return r.Name }},
		{Header: "Region", Value: func(r Resource) string { return r.Region }},
		{Header: "ARN", Value: func(r Resource) string { return r.ARN }},
		rawDataColumn("RetentionInDays"),
		rawDataColumn("StoredBytes"),
		rawDataColumn("MetricFilters"),
		rawDataColumn("SubscriptionFilters"),
		rawDataColumn("KmsKey"),
		rawDataColumn("CreationTime"),
	}
}

// Name returns the resource name of the collector.
func (*CloudWatchLogsCollector) Name() string {
	return "cloudwatch_logs"
}

// ShouldSort returns whether the collected resources should be sorted.
func (*CloudWatchLogsCollector) ShouldSort() bool {
	return true
}
