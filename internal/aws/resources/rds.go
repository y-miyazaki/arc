package resources

import (
	"context"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/y-miyazaki/arc/internal/aws/helpers"
)

const (
	// DefaultZeroString is the default string value for zero numeric values
	DefaultZeroString = "0"
)

// RDSCollector collects RDS resources.
// It uses dependency injection to manage RDS clients for multiple regions.
type RDSCollector struct {
	clients      map[string]*rds.Client
	nameResolver *helpers.NameResolver
}

// NewRDSCollector creates a new RDS collector with clients for the specified regions.
// This constructor follows the standard naming convention for dependency injection:
// New<ServiceName>Collector(cfg *aws.Config, regions []string, nameResolver *helpers.NameResolver) (*<ServiceName>Collector, error)
//
// Parameters:
//   - cfg: AWS configuration with credentials
//   - regions: List of AWS regions to create RDS clients for
//   - nameResolver: Shared NameResolver instance for resource name resolution
//
// Returns:
//   - *RDSCollector: Initialized collector with regional clients and name resolver
//   - error: Error if client creation fails
func NewRDSCollector(cfg *aws.Config, regions []string, nameResolver *helpers.NameResolver) (*RDSCollector, error) {
	clients, err := helpers.CreateRegionalClients(cfg, regions, func(c *aws.Config, region string) *rds.Client {
		return rds.NewFromConfig(*c, func(o *rds.Options) {
			o.Region = region
		})
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create RDS clients: %w", err)
	}

	return &RDSCollector{
		clients:      clients,
		nameResolver: nameResolver,
	}, nil
}

// Collect collects RDS resources for the specified region.
// The collector must have been initialized with a client for this region.
func (c *RDSCollector) Collect(ctx context.Context, region string) ([]Resource, error) {
	svc, ok := c.clients[region]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoClientForRegion, region)
	}

	var resources []Resource

	// Get KMS keys for name resolution
	kmsKeys, err := c.nameResolver.GetAllKMSKeys(ctx, region)
	if err != nil {
		return resources, fmt.Errorf("failed to get KMS keys: %w", err)
	}

	// Track cluster member instances to avoid duplicates
	clusterMemberInstances := make(map[string]string) // instanceID -> clusterID|role

	// First, collect all clusters
	var dbClusters []types.DBCluster
	clusterPaginator := rds.NewDescribeDBClustersPaginator(svc, &rds.DescribeDBClustersInput{})
	for clusterPaginator.HasMorePages() {
		page, pageErr := clusterPaginator.NextPage(ctx)
		if pageErr != nil {
			return resources, fmt.Errorf("failed to describe db clusters: %w", pageErr)
		}
		dbClusters = append(dbClusters, page.DBClusters...)
	}

	// Get all instances for later lookup
	var dbInstances []types.DBInstance
	instancePaginator := rds.NewDescribeDBInstancesPaginator(svc, &rds.DescribeDBInstancesInput{})
	for instancePaginator.HasMorePages() {
		page, pageErr := instancePaginator.NextPage(ctx)
		if pageErr != nil {
			return resources, fmt.Errorf("failed to describe db instances: %w", pageErr)
		}
		dbInstances = append(dbInstances, page.DBInstances...)
	}

	// Build instance map for quick lookup
	instanceMap := make(map[string]*types.DBInstance)
	for i := range dbInstances {
		inst := &dbInstances[i]
		instanceMap[helpers.StringValue(inst.DBInstanceIdentifier)] = inst
	}

	// Process clusters
	for i := range dbClusters {
		cluster := &dbClusters[i]
		clusterID := helpers.StringValue(cluster.DBClusterIdentifier)

		// Kerberos Auth
		var kerberosAuth *bool
		for j := range cluster.DomainMemberships {
			if helpers.StringValue(cluster.DomainMemberships[j].Status) == "joined" {
				kerberosAuth = aws.Bool(true)
				break
			}
		}

		lifecycleSupport := helpers.StringValue(cluster.EngineLifecycleSupport)

		// Add cluster resource
		resources = append(resources, NewResource(&ResourceInput{
			Category:     categoryRDS,
			SubCategory1: "DBCluster",
			Name:         cluster.DBClusterIdentifier,
			Region:       region,
			RawData: map[string]any{
				keyID:                               cluster.DBClusterIdentifier,
				keyType:                             "DBCluster",
				keyEngine:                           cluster.Engine,
				keyVersion:                          cluster.EngineVersion,
				keyMultiAZ:                          cluster.MultiAZ,
				"DBClusterMembers":                  strconv.Itoa(len(cluster.DBClusterMembers)),
				keyEngineLifecycleSupport:           cluster.EngineLifecycleSupport,
				keyIAMDatabaseAuthenticationEnabled: cluster.IAMDatabaseAuthenticationEnabled,
				keyKerberosAuth:                     kerberosAuth,
				keyKmsKey:                           helpers.ResolveNameFromMap(cluster.KmsKeyId, kmsKeys),
				keyAvailabilityZone:                 cluster.AvailabilityZones,
				keyBackupRetentionPeriod:            cluster.BackupRetentionPeriod,
			},
		}))

		// Process cluster members
		for i := range cluster.DBClusterMembers {
			member := &cluster.DBClusterMembers[i]
			memberID := helpers.StringValue(member.DBInstanceIdentifier)
			role := "Reader"
			if aws.ToBool(member.IsClusterWriter) {
				role = "Writer"
			}
			clusterMemberInstances[memberID] = clusterID + "|" + role
		}

		// Get cluster member instances
		for j := range cluster.DBClusterMembers {
			member := &cluster.DBClusterMembers[j]
			memberID := helpers.StringValue(member.DBInstanceIdentifier)
			role := "Reader"
			if aws.ToBool(member.IsClusterWriter) {
				role = "Writer"
			}

			// Look up instance details
			if inst, ok2 := instanceMap[memberID]; ok2 {
				instLifecycleSupport := aws.ToString(inst.EngineLifecycleSupport)
				if instLifecycleSupport == "" {
					instLifecycleSupport = lifecycleSupport
				}

				resources = append(resources, NewResource(&ResourceInput{
					Category:     categoryRDS,
					SubCategory1: "",
					SubCategory2: "DBInstance",
					Name:         memberID,
					Region:       region,
					RawData: map[string]any{
						keyID:                               memberID,
						keyType:                             fmt.Sprintf("DBInstance (%s)", role),
						keyEngine:                           inst.Engine,
						keyVersion:                          inst.EngineVersion,
						"InstanceClass":                     inst.DBInstanceClass,
						"AllocatedStorage":                  inst.AllocatedStorage,
						keyMultiAZ:                          inst.MultiAZ,
						keyEngineLifecycleSupport:           instLifecycleSupport,
						keyIAMDatabaseAuthenticationEnabled: cluster.IAMDatabaseAuthenticationEnabled,
						keyKerberosAuth:                     kerberosAuth,
						keyKmsKey:                           helpers.ResolveNameFromMap(cluster.KmsKeyId, kmsKeys),
						keyAvailabilityZone:                 inst.AvailabilityZone,
						keyBackupRetentionPeriod:            cluster.BackupRetentionPeriod,
					},
				}))
			}
		}
	}

	// Process standalone instances (not part of any cluster)
	for i := range dbInstances {
		inst := &dbInstances[i]
		// Not StringValue: it returns "N/A" for nil, which would skip every standalone instance.
		clusterID := aws.ToString(inst.DBClusterIdentifier)

		// Skip if part of a cluster
		if clusterID != "" {
			continue
		}

		// Kerberos Auth
		var kerberosAuth *bool
		for j := range inst.DomainMemberships {
			if helpers.StringValue(inst.DomainMemberships[j].Status) == "joined" {
				kerberosAuth = aws.Bool(true)
				break
			}
		}

		resources = append(resources, NewResource(&ResourceInput{
			Category:     categoryRDS,
			SubCategory1: "DBInstance",
			Name:         inst.DBInstanceIdentifier,
			Region:       region,
			RawData: map[string]any{
				keyID:                               inst.DBInstanceIdentifier,
				keyType:                             "DBInstance",
				keyEngine:                           inst.Engine,
				keyVersion:                          inst.EngineVersion,
				"InstanceClass":                     inst.DBInstanceClass,
				"AllocatedStorage":                  inst.AllocatedStorage,
				keyMultiAZ:                          inst.MultiAZ,
				keyEngineLifecycleSupport:           inst.EngineLifecycleSupport,
				keyIAMDatabaseAuthenticationEnabled: inst.IAMDatabaseAuthenticationEnabled,
				keyKerberosAuth:                     kerberosAuth,
				keyKmsKey:                           helpers.ResolveNameFromMap(inst.KmsKeyId, kmsKeys),
				keyAvailabilityZone:                 inst.AvailabilityZone,
				keyBackupRetentionPeriod:            inst.BackupRetentionPeriod,
			},
		}))
	}

	return resources, nil
}

// GetColumns returns the CSV columns for the collector.
func (*RDSCollector) GetColumns() []Column {
	return []Column{
		{Header: "Category", Value: func(r Resource) string { return r.Category }},
		{Header: "SubCategory1", Value: func(r Resource) string { return r.SubCategory1 }},
		{Header: "SubCategory2", Value: func(r Resource) string { return r.SubCategory2 }},
		{Header: "Name", Value: func(r Resource) string { return r.Name }},
		{Header: "Region", Value: func(r Resource) string { return r.Region }},
		rawDataColumn(keyID),
		rawDataColumn(keyType),
		rawDataColumn(keyEngine),
		rawDataColumn(keyVersion),
		rawDataColumn("InstanceClass"),
		rawDataColumn("AllocatedStorage"),
		rawDataColumn(keyMultiAZ),
		rawDataColumn("DBClusterMembers"),
		rawDataColumn(keyEngineLifecycleSupport),
		rawDataColumn(keyIAMDatabaseAuthenticationEnabled),
		rawDataColumn(keyKerberosAuth),
		rawDataColumn(keyKmsKey),
		rawDataColumn(keyAvailabilityZone),
		rawDataColumn(keyBackupRetentionPeriod),
	}
}

// Name returns the resource name of the collector.
func (*RDSCollector) Name() string {
	return categoryRDS
}

// ShouldSort returns whether the collected resources should be sorted.
// RDS should not be sorted to maintain parent-child order (Cluster -> Instance)
func (*RDSCollector) ShouldSort() bool {
	return false
}
