package resources

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/batch"
	batchtypes "github.com/aws/aws-sdk-go-v2/service/batch/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	cachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	kinesistypes "github.com/aws/aws-sdk-go-v2/service/kinesis/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/smithy-go/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/y-miyazaki/arc/internal/aws/helpers"
)

// fakeAWS answers every SDK call from respond, before anything is signed or sent.
func fakeAWS(respond func(params any) any) *aws.Config {
	return &aws.Config{APIOptions: []func(*middleware.Stack) error{func(s *middleware.Stack) error {
		return s.Initialize.Add(middleware.InitializeMiddlewareFunc("fake", func(_ context.Context, in middleware.InitializeInput, _ middleware.InitializeHandler) (middleware.InitializeOutput, middleware.Metadata, error) {
			out := respond(in.Parameters)
			if out == nil {
				return middleware.InitializeOutput{}, middleware.Metadata{}, fmt.Errorf("unexpected call %T", in.Parameters)
			}
			return middleware.InitializeOutput{Result: out}, middleware.Metadata{}, nil
		}), middleware.After)
	}}}
}

// page returns first for a nil token and second otherwise.
func page[T any](token *string, first, second T) T {
	if token == nil {
		return first
	}
	return second
}

func TestCollectorsReadEverything(t *testing.T) {
	t.Parallel()
	next := aws.String("2")

	tests := []struct {
		name       string
		newCollect func(*aws.Config, []string, *helpers.NameResolver) (Collector, error)
		respond    func(params any) any
		// want is "Name|RawData[key]" for every expected resource.
		key  string
		want []string
	}{
		{
			name:       "batch job definition without container properties",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewBatchCollector(c, r, n) },
			respond: func(params any) any {
				switch params.(type) {
				case *batch.DescribeJobQueuesInput:
					return &batch.DescribeJobQueuesOutput{}
				case *batch.DescribeComputeEnvironmentsInput:
					return &batch.DescribeComputeEnvironmentsOutput{}
				case *batch.DescribeJobDefinitionsInput:
					return &batch.DescribeJobDefinitionsOutput{JobDefinitions: []batchtypes.JobDefinition{{JobDefinitionName: aws.String("multinode"), Revision: aws.Int32(1)}}}
				}
				return nil
			},
			key:  "Image",
			want: []string{"multinode:1|N/A"},
		},
		{
			name:       "rds instances on a second page",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewRDSCollector(c, r, n) },
			respond: func(params any) any {
				switch in := params.(type) {
				case *kms.ListKeysInput:
					return &kms.ListKeysOutput{}
				case *kms.ListAliasesInput:
					return &kms.ListAliasesOutput{}
				case *rds.DescribeDBClustersInput:
					return page(in.Marker,
						&rds.DescribeDBClustersOutput{Marker: next, DBClusters: []rdstypes.DBCluster{{DBClusterIdentifier: aws.String("c1")}}},
						&rds.DescribeDBClustersOutput{DBClusters: []rdstypes.DBCluster{{DBClusterIdentifier: aws.String("c2")}}})
				case *rds.DescribeDBInstancesInput:
					return page(in.Marker,
						&rds.DescribeDBInstancesOutput{Marker: next, DBInstances: []rdstypes.DBInstance{{DBInstanceIdentifier: aws.String("i1")}}},
						&rds.DescribeDBInstancesOutput{DBInstances: []rdstypes.DBInstance{{DBInstanceIdentifier: aws.String("i2")}}})
				}
				return nil
			},
			key:  "ID",
			want: []string{"c1|c1", "c2|c2", "i1|i1", "i2|i2"},
		},
		{
			name:       "rds cluster member inherits the cluster lifecycle support",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewRDSCollector(c, r, n) },
			respond: func(params any) any {
				switch params.(type) {
				case *kms.ListKeysInput:
					return &kms.ListKeysOutput{}
				case *kms.ListAliasesInput:
					return &kms.ListAliasesOutput{}
				case *rds.DescribeDBClustersInput:
					return &rds.DescribeDBClustersOutput{DBClusters: []rdstypes.DBCluster{{DBClusterIdentifier: aws.String("c"), EngineLifecycleSupport: aws.String("extended"), DBClusterMembers: []rdstypes.DBClusterMember{{DBInstanceIdentifier: aws.String("m")}}}}}
				case *rds.DescribeDBInstancesInput:
					return &rds.DescribeDBInstancesOutput{DBInstances: []rdstypes.DBInstance{{DBInstanceIdentifier: aws.String("m"), DBClusterIdentifier: aws.String("c")}}}
				}
				return nil
			},
			key:  "EngineLifecycleSupport",
			want: []string{"c|extended", "m|extended"},
		},
		{
			name:       "elasticache cluster outside a replication group",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewElastiCacheCollector(c, r, n) },
			respond: func(params any) any {
				switch params.(type) {
				case *ec2.DescribeSecurityGroupsInput:
					return &ec2.DescribeSecurityGroupsOutput{}
				case *elasticache.DescribeReplicationGroupsInput:
					return &elasticache.DescribeReplicationGroupsOutput{}
				case *elasticache.DescribeCacheClustersInput:
					return &elasticache.DescribeCacheClustersOutput{CacheClusters: []cachetypes.CacheCluster{{CacheClusterId: aws.String("memcached"), Engine: aws.String("memcached")}}}
				}
				return nil
			},
			key:  "Engine",
			want: []string{"memcached|memcached"},
		},
		{
			name:       "api gateway authorizers on a second page",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewAPIGatewayCollector(c, r, n) },
			respond: func(params any) any {
				switch in := params.(type) {
				case *apigateway.GetRestApisInput:
					return &apigateway.GetRestApisOutput{Items: []apigwtypes.RestApi{{Id: aws.String("a"), Name: aws.String("api")}}}
				case *apigateway.GetStagesInput:
					return &apigateway.GetStagesOutput{}
				case *apigateway.GetAuthorizersInput:
					return page(in.Position,
						&apigateway.GetAuthorizersOutput{Position: next, Items: []apigwtypes.Authorizer{{Name: aws.String("auth1")}}},
						&apigateway.GetAuthorizersOutput{Items: []apigwtypes.Authorizer{{Name: aws.String("auth2")}}})
				case *apigatewayv2.GetApisInput:
					return &apigatewayv2.GetApisOutput{}
				}
				return nil
			},
			key:  "ProtocolType",
			want: []string{"api|REST", "auth1|", "auth2|"},
		},
		{
			name:       "iam group members on a second page",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewIAMUserGroupCollector(c, r, n) },
			respond: func(params any) any {
				switch in := params.(type) {
				case *iam.ListUsersInput:
					return &iam.ListUsersOutput{}
				case *iam.ListGroupsInput:
					return &iam.ListGroupsOutput{Groups: []iamtypes.Group{{GroupName: aws.String("g")}}}
				case *iam.GetGroupInput:
					return page(in.Marker,
						&iam.GetGroupOutput{IsTruncated: true, Marker: next, Users: []iamtypes.User{{UserName: aws.String("u1")}}},
						&iam.GetGroupOutput{Users: []iamtypes.User{{UserName: aws.String("u2")}}})
				case *iam.ListAttachedGroupPoliciesInput:
					return &iam.ListAttachedGroupPoliciesOutput{}
				}
				return nil
			},
			key:  "AttachedUsers",
			want: []string{"g|u1\nu2"},
		},
		{
			name:       "sqs queues past the first thousand",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewSQSCollector(c, r, n) },
			respond: func(params any) any {
				switch in := params.(type) {
				case *sqs.ListQueuesInput:
					// SQS returns NextToken only when MaxResults is set.
					first := &sqs.ListQueuesOutput{QueueUrls: []string{"https://sqs/1/q1"}}
					if in.MaxResults != nil {
						first.NextToken = next
					}
					return page(in.NextToken, first, &sqs.ListQueuesOutput{QueueUrls: []string{"https://sqs/1/q2"}})
				case *sqs.GetQueueAttributesInput:
					return &sqs.GetQueueAttributesOutput{Attributes: map[string]string{"DelaySeconds": "0"}}
				}
				return nil
			},
			key:  "DelaySeconds",
			want: []string{"q1|0", "q2|0"},
		},
		{
			name:       "cloudwatch composite alarms",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewCloudWatchAlarmsCollector(c, r, n) },
			respond: func(params any) any {
				in, ok := params.(*cloudwatch.DescribeAlarmsInput)
				if !ok {
					return nil
				}
				out := &cloudwatch.DescribeAlarmsOutput{MetricAlarms: []cwtypes.MetricAlarm{{AlarmName: aws.String("metric"), MetricName: aws.String("CPU")}}}
				// Without AlarmTypes, CloudWatch returns metric alarms only.
				for _, alarmType := range in.AlarmTypes {
					if alarmType == cwtypes.AlarmTypeCompositeAlarm {
						out.CompositeAlarms = []cwtypes.CompositeAlarm{{AlarmName: aws.String("composite")}}
					}
				}
				return out
			},
			key:  "MetricName",
			want: []string{"metric|CPU", "composite|Composite"},
		},
		{
			name:       "kinesis shards on a second page",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewKinesisCollector(c, r, n) },
			respond: func(params any) any {
				switch in := params.(type) {
				case *firehose.ListDeliveryStreamsInput:
					return &firehose.ListDeliveryStreamsOutput{}
				case *kinesis.ListStreamsInput:
					return &kinesis.ListStreamsOutput{StreamNames: []string{"s"}, HasMoreStreams: aws.Bool(false)}
				case *kinesis.DescribeStreamInput:
					return page(in.ExclusiveStartShardId,
						&kinesis.DescribeStreamOutput{StreamDescription: &kinesistypes.StreamDescription{StreamName: aws.String("s"), HasMoreShards: aws.Bool(true), Shards: []kinesistypes.Shard{{ShardId: aws.String("1")}, {ShardId: aws.String("2")}}}},
						&kinesis.DescribeStreamOutput{StreamDescription: &kinesistypes.StreamDescription{StreamName: aws.String("s"), HasMoreShards: aws.Bool(false), Shards: []kinesistypes.Shard{{ShardId: aws.String("3")}}}})
				}
				return nil
			},
			key:  "Shards",
			want: []string{"s|3"},
		},
		{
			name:       "ses configuration sets on a second page",
			newCollect: func(c *aws.Config, r []string, n *helpers.NameResolver) (Collector, error) { return NewSESCollector(c, r, n) },
			respond: func(params any) any {
				switch in := params.(type) {
				case *sesv2.ListEmailIdentitiesInput:
					return &sesv2.ListEmailIdentitiesOutput{}
				case *sesv2.ListConfigurationSetsInput:
					return page(in.NextToken,
						&sesv2.ListConfigurationSetsOutput{NextToken: next, ConfigurationSets: []string{"set1"}},
						&sesv2.ListConfigurationSetsOutput{ConfigurationSets: []string{"set2"}})
				case *sesv2.GetConfigurationSetInput:
					return &sesv2.GetConfigurationSetOutput{}
				case *sesv2.GetConfigurationSetEventDestinationsInput:
					return &sesv2.GetConfigurationSetEventDestinationsOutput{}
				}
				return nil
			},
			key:  "SendingEnabled",
			want: []string{"set1|false", "set2|false"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := fakeAWS(tt.respond)
			regions := []string{"us-east-1"}
			resolver, err := helpers.NewNameResolver(cfg, regions)
			require.NoError(t, err)
			collector, err := tt.newCollect(cfg, regions, resolver)
			require.NoError(t, err)

			res, err := collector.Collect(context.Background(), "us-east-1")
			require.NoError(t, err)
			got := make([]string, 0, len(res))
			for i := range res {
				got = append(got, res[i].Name+"|"+helpers.GetMapValue(res[i].RawData, tt.key))
			}
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}
