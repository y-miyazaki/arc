# ARC - AWS Resource Collector

![Go](https://custom-icon-badges.herokuapp.com/badge/Go-00ADD8.svg?logo=Go&logoColor=white)
![Apache-2.0](https://custom-icon-badges.herokuapp.com/badge/license-Apache%202.0-8BB80A.svg?logo=law&logoColor=white)
[![GitHub release](https://img.shields.io/github/release/y-miyazaki/arc.svg)](https://github.com/y-miyazaki/arc/releases/latest)
[![on-cd-go-releaser](https://github.com/y-miyazaki/arc/actions/workflows/on-cd-go-releaser.yaml/badge.svg)](https://github.com/y-miyazaki/arc/actions/workflows/on-cd-go-releaser.yaml)

ARC is a command-line tool for collecting AWS resource information across multiple services and regions, generating organized CSV files and an interactive HTML viewer for easy browsing.

## Features

- 🚀 **Fast & Concurrent** - Parallel collection of resources with configurable concurrency
- 📊 **Multiple Output Formats** - CSV files and interactive HTML viewer
- 🔍 **Comprehensive Coverage** - Support for 35+ AWS services and categories including ACM, API Gateway, Batch, CloudFormation, CloudFront, CloudWatch Alarms, CloudWatch Logs, Cognito Identity Pool, Cognito User Pool, DynamoDB, EC2, ECR, ECS, EFS, ElastiCache, ELB, EventBridge, Glue, IAM Policy/Role/User Group, Kinesis, KMS, Lambda, QuickSight, RDS, Redshift, Route 53, S3, Secrets Manager, SES, SNS, SQS, Step Functions, Transfer Family, VPC, and WAF.
- 🌏 **Multi-Region Support** - Collect resources from multiple AWS regions
- 🎯 **Selective Collection** - Choose specific resource categories to collect
- 📁 **Organized Output** - Automatically organized by AWS account ID and resource type

## Screenshots

### Interactive HTML Viewer

ARC generates an interactive HTML viewer that allows you to browse collected resources with ease:

![HTML Viewer Overview](docs/images/html-viewer-overview.png)
_Interactive HTML viewer showing AWS resources organized by service category_

The HTML viewer features:

- 📋 **Category Sidebar** - One entry per collected category; the search box filters the category names
- 📊 **DataTables Integration** - Search, sort, and paginate the rows of the selected category
- 💾 **Download Options** - Download the selected category CSV, or all CSV files as `resources.zip`
- 🔒 **Column Locking** - Lock the first three columns for easier horizontal scrolling
- 🕒 **Generation Time** - Shows when ARC generated the viewer, in UTC
- 🎨 **Designs** - Switch between Default, Compact, and Dark
- 📄 **Long Values** - Cells with seven or more lines are collapsed; click to expand

The viewer loads DataTables and Papa Parse from public CDNs, so the browser needs access to `cdn.datatables.net` and `cdn.jsdelivr.net`. Without access, the viewer shows an error instead of the table, and the CSV downloads still work.

## Table of Contents

- [Installation](#installation)
- [Quick Start](#quick-start)
- [Usage](#usage)
- [Supported AWS Services](#supported-aws-services)
- [Output Format](#output-format)
- [Configuration](#configuration)
- [Examples](#examples)
- [Development](#development)
- [Contributing](#contributing)
- [License](#license)

## Installation

### Using Go Install

```bash
go install github.com/y-miyazaki/arc/cmd/arc@latest
```

### Using Release tar.gz

You can download a prebuilt release tarball from the project's Releases page and install it quickly. The examples below use the v1.0.18 release; replace `v1.0.18` with the version you need.

Available platforms:

- Linux (amd64, arm64)
- macOS (amd64, arm64)
- Windows (amd64)

Linux (AMD64) example:

```bash
VERSION=v1.0.18 && curl -L https://github.com/y-miyazaki/arc/releases/download/${VERSION}/arc-linux-amd64.tar.gz | tar -xzf - && sudo mv arc /usr/local/bin/ && sudo chmod +x /usr/local/bin/arc
```

macOS (ARM64) example:

```bash
VERSION=v1.0.18 && curl -L https://github.com/y-miyazaki/arc/releases/download/${VERSION}/arc-darwin-arm64.tar.gz | tar -xzf - && sudo mv arc /usr/local/bin/ && sudo chmod +x /usr/local/bin/arc
```

Notes:

- The release typically ships a `checksums.txt` file; prefer verifying the checksum before installing.
- For Windows, download the `.tar.gz` asset from the Releases page and extract the `arc.exe` binary.
- We recommend using the release tarballs for production/distribution. `go install` is convenient for development but will produce a full-featured build from source.

### Verify Installation

```bash
arc --version
```

## Quick Start

1. **Configure AWS Credentials**

```bash
# Using AWS CLI
aws configure

# Or set environment variables
export AWS_ACCESS_KEY_ID=your_access_key
export AWS_SECRET_ACCESS_KEY=your_secret_key
export AWS_DEFAULT_REGION=ap-northeast-1
```

2. **Collect All Resources**

```bash
arc --html
```

3. **View Results**

```bash
# CSV files will be in ./output/{account-id}/resources/
ls -lh ./output/*/resources/
```

### Serve the HTML locally (recommended)

The generated HTML viewer fetches CSV files over HTTP, so opening `index.html` with the `file://` protocol may fail due to browser restrictions. Start a simple local HTTP server in the `output` directory and open the viewer over `http://`.

Python 3 (built-in):

```bash
# Serve the whole output directory on port 8000
python3 -m http.server 8000 --directory ./output

# Or serve a specific account folder (replace ACCOUNT_ID)
python3 -m http.server 8000 --directory ./output/ACCOUNT_ID

# Bind to localhost for safety
python3 -m http.server 8000 --bind 127.0.0.1 --directory ./output

# Then open in your browser:
# http://127.0.0.1:8000/ACCOUNT_ID/index.html
```

Alternatives:

- Node.js: `npx http-server ./output -p 8000`
- Use your OS bundled web server if preferred. Serving via HTTP resolves fetch/CORS issues when loading CSVs from the HTML viewer.

## Usage

### Basic Commands

```bash
# Collect all resources in default region
arc

# Collect all resources with HTML output
arc --html

# Collect specific categories
arc -c ec2,s3_bucket,lambda

# Collect Step Functions with HTML output
arc -c stepfunctions -H

# Collect from specific region
arc -r us-east-1

# Collect from multiple regions
arc -r ap-northeast-1,us-east-1,eu-west-1

# Use specific AWS profile
arc --profile production

# Set output directory
arc -D /path/to/output

# Enable verbose logging
arc --verbose
```

### Regions

`us-east-1` is always collected in addition to the regions you specify, because global services (CloudFront, IAM, Route 53, S3, and CloudFront-scope WAF) are collected there. Regional services in `us-east-1` are included too, so `arc -r ap-northeast-1` also lists, for example, EC2 instances in `us-east-1`. The first region you specify is used to initialize the AWS configuration.

### Command-Line Options

```
OPTIONS:
   --verbose                   Enable verbose output
   --region, -r value          AWS region(s) to use (comma-separated) (default: "ap-northeast-1") [$AWS_DEFAULT_REGION]
   --profile value             AWS profile to use [$AWS_PROFILE]
   --output-dir, -D value      Base output directory (default: "./output")
   --categories, -c value      Comma-separated list of categories to collect
   --html, -H                  Generate HTML index (default: false)
   --concurrency, -C value     Maximum number of category/region collections run in parallel (default: 5)
   --timeout value             Maximum total execution time (for example: 5m, 30m, 1h). Set 0 to disable (default: 30m0s)
   --help, -h                  show help
   --version, -v               print the version
```

An unknown category name is logged as a warning and skipped.

## Supported AWS Services

| Service           | Category Name           | Description                                                               |
| ----------------- | ----------------------- | ------------------------------------------------------------------------- |
| ACM               | `acm`                   | Certificate Manager                                                       |
| API Gateway       | `apigateway`            | REST and HTTP APIs                                                        |
| Batch             | `batch`                 | Batch computing                                                           |
| CloudFormation    | `cloudformation`        | Infrastructure as Code stacks                                             |
| CloudFront        | `cloudfront`            | Content Delivery Network                                                  |
| CloudWatch Alarms | `cloudwatch_alarms`     | Monitoring alarms                                                         |
| CloudWatch Logs   | `cloudwatch_logs`       | Log groups                                                                |
| Cognito Identity  | `cognito_identity_pool` | Identity                                                                  |
| Cognito User Pool | `cognito_user_pool`     | User pool                                                                 |
| DynamoDB          | `dynamodb`              | NoSQL database tables                                                     |
| EC2               | `ec2`                   | Virtual machines and related resources                                    |
| ECR               | `ecr`                   | Container registry                                                        |
| ECS               | `ecs`                   | Container orchestration                                                   |
| EFS               | `efs`                   | Elastic File System                                                       |
| ElastiCache       | `elasticache`           | In-memory cache                                                           |
| ELB               | `elb`                   | Load balancers (ALB, NLB)                                                 |
| EventBridge       | `eventbridge`           | Rules and Scheduler schedules                                             |
| Glue              | `glue`                  | Data integration jobs and databases                                       |
| IAM Policy        | `iam_policy`            | Customer-managed IAM Policies                                             |
| IAM Role          | `iam_role`              | IAM Roles with attached policies and last used info                       |
| IAM User/Group    | `iam_user_group`        | IAM Users and Groups                                                      |
| Kinesis           | `kinesis`               | Data streams and Firehose delivery streams                                |
| KMS               | `kms`                   | Key Management Service                                                    |
| Lambda            | `lambda`                | Serverless functions                                                      |
| QuickSight        | `quicksight`            | BI data sources and analyses                                              |
| RDS               | `rds`                   | Relational databases                                                      |
| Redshift          | `redshift`              | Data warehouse                                                            |
| Route 53          | `route53`               | Hosted zones and DNS records                                              |
| S3 Bucket         | `s3_bucket`             | Object storage                                                            |
| Secrets Manager   | `secretsmanager`        | Secrets storage                                                           |
| SNS               | `sns`                   | Simple Notification Service                                               |
| SES               | `ses`                   | Simple Email Service (identities, configuration sets, event destinations) |
| SQS               | `sqs`                   | Simple Queue Service                                                      |
| Step Functions    | `stepfunctions`         | State machines and activities                                             |
| Transfer Family   | `transferfamily`        | Managed file transfer servers                                             |
| VPC               | `vpc`                   | Virtual Private Cloud and networking                                      |
| WAF               | `waf`                   | Web Application Firewall                                                  |

## Output Format

### Directory Structure

```
output/
└── {account-id}/
    ├── index.html          # Interactive HTML viewer (--html only)
    ├── files.json          # Manifest for HTML viewer (--html only)
    ├── resources.zip       # all resources csv zip (--html only)
    └── resources/
        ├── all.csv         # Combined CSV of all resources
        ├── ec2.csv         # EC2-specific resources
        ├── s3_bucket.csv   # S3 Bucket-specific resources
        └── ...             # Other service-specific CSVs
```

### CSV Format

Each CSV file contains:

- **Category** - Service category (e.g., ec2, s3_bucket). It is not always the category name used with `-c` and in file names: `cloudwatch_alarms` and `cloudwatch_logs` write `cloudwatch`, `cognito_identity_pool` and `cognito_user_pool` write `cognito`, `iam_role` writes `iam_role_policy`, and `ses` writes `SES`
- **SubCategory1** - Resource type (e.g., Instance, Bucket)
- **SubCategory2** - Additional classification (collectors that need it)
- **Name** - Resource name
- **Region** - AWS region
- Service-specific attributes

A value that a spreadsheet would run as a formula (it starts with `=`, `+`, `-`, `@`, a tab, or a line break, and is not a number or a lone `-`) is written with a leading single quote (`'`). The HTML viewer shows the same value.

A category with no resources has no CSV file. ARC does not delete files left by an earlier run, so a CSV of a category that is now empty or not selected stays in `resources/` and is also packed into `resources.zip`. The HTML viewer also lists the old file of a category that was collected again and is now empty. Use a new or emptied output directory when the output must reflect one run only.

### Sensitive Values in the Output

The output holds configuration values as AWS returns them, without masking. For example, the `secretsmanager` category writes secret values to the `SecretString` column when the credentials allow `secretsmanager:GetSecretValue`, and the `lambda` and `ecs` categories include environment variables. Treat `all.csv`, the category CSV files, and `resources.zip` as confidential: limit who can read them, and review them before uploading them as CI artifacts or serving the viewer to others. The example IAM policy below does not allow `secretsmanager:GetSecretValue`.

### Partial Failures

When an API call fails, for example because of a missing permission, ARC still writes everything it could collect, logs the failed operations per category and region, and exits with code 1. An item that does not exist or an optional setting that is not configured is not a failure. A missing `secretsmanager:GetSecretValue` permission is not a failure either: the `SecretString` column stays empty.

When `--timeout` expires or the run is interrupted (SIGINT or SIGTERM) during collection, ARC writes the CSV files for what it had collected and exits with code 1. It does not generate the HTML viewer files in that case, even with `--html`.

Step Functions state machines encrypted with a customer managed KMS key also need `kms:Decrypt` on that key. Without it, they are reported as failures.

### HTML Viewer

With `--html`, ARC also writes the viewer. See [Interactive HTML Viewer](#interactive-html-viewer) for its features and [Serve the HTML locally](#serve-the-html-locally-recommended) for how to open it.

## Configuration

### Environment Variables

- `AWS_ACCESS_KEY_ID` - AWS access key
- `AWS_SECRET_ACCESS_KEY` - AWS secret key
- `AWS_SESSION_TOKEN` - AWS session token (for temporary credentials)
- `AWS_DEFAULT_REGION` - Default AWS region
- `AWS_PROFILE` - AWS profile name

ARC takes the target regions only from `--region` or `AWS_DEFAULT_REGION`. `AWS_REGION` and the region of the AWS profile do not change them; without either, ARC uses `ap-northeast-1`.

### AWS Permissions

The tool requires read-only permissions for the services you want to collect.

If you use HTML output, ARC also tries to call Account Management GetAccountInformation to show accountName(accountID) in the viewer header. If this permission is missing, ARC safely falls back to accountID only.

Example IAM policy:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["acm:List*", "acm:Describe*", "account:GetAccountInformation", "apigateway:GET", "batch:Describe*", "batch:List*", "cloudformation:List*", "cloudformation:Describe*", "cloudfront:List*", "cloudfront:Get*", "cloudwatch:Describe*", "logs:Describe*", "logs:List*", "cognito-identity:List*", "cognito-identity:Describe*", "cognito-idp:List*", "cognito-idp:Describe*", "dynamodb:List*", "dynamodb:Describe*", "ec2:Describe*", "ecr:Describe*", "ecr:GetLifecyclePolicy", "ecr:List*", "ecs:List*", "ecs:Describe*", "elasticfilesystem:Describe*", "elasticache:Describe*", "elasticloadbalancing:Describe*", "elasticloadbalancing:GetLoadBalancerWebACL", "events:List*", "events:Describe*", "firehose:Describe*", "firehose:List*", "glue:Get*", "glue:List*", "iam:List*", "iam:Get*", "kinesis:Describe*", "kinesis:List*", "kms:List*", "kms:Describe*", "lambda:List*", "lambda:Get*", "quicksight:Describe*", "quicksight:List*", "quicksight:Search*", "rds:Describe*", "redshift:Describe*", "route53:Get*", "route53:List*", "s3:List*", "s3:Get*", "scheduler:Get*", "scheduler:List*", "secretsmanager:List*", "secretsmanager:Describe*", "ses:List*", "ses:Get*", "ses:Describe*", "sns:List*", "sns:Get*", "sqs:List*", "sqs:Get*", "states:List*", "states:Describe*", "sts:GetCallerIdentity", "transfer:Describe*", "transfer:List*", "wafv2:List*", "wafv2:Get*"],
      "Resource": "*"
    }
  ]
}
```

## Examples

### Collect Specific Resources

```bash
# Only EC2 instances and S3 buckets
arc -c ec2,s3_bucket

# Only Lambda functions with HTML output
arc -c lambda --html

# Only Step Functions state machines and activities
arc -c stepfunctions -H

# DynamoDB tables in multiple regions
arc -c dynamodb -r ap-northeast-1,us-east-1
```

### Multi-Account Collection

```bash
# Collect from production account
arc --profile production -D ./output/production

# Collect from staging account
arc --profile staging -D ./output/staging

# Collect from development account
arc --profile development -D ./output/development
```

### CI/CD Integration

```yaml
# Example GitHub Actions workflow
# SECURITY NOTE: Using IAM roles (OIDC) is strongly recommended over access keys.
# See: https://docs.github.com/en/actions/deployment/security-hardening-your-deployments/configuring-openid-connect-in-amazon-web-services
name: AWS Resource Inventory
on:
  schedule:
    - cron: "0 0 * * 0" # Weekly on Sunday

jobs:
  collect:
    runs-on: ubuntu-latest
    # Recommended: Use OIDC with IAM role
    permissions:
      id-token: write
      contents: read
    steps:
      - uses: actions/checkout@v3

      - name: Setup Go
        uses: actions/setup-go@v4
        with:
          go-version: "1.27.4"

      - name: Install arc
        run: go install github.com/y-miyazaki/arc/cmd/arc@latest

      # Recommended: Configure AWS credentials with IAM role (OIDC)
      - name: Configure AWS credentials
        uses: aws-actions/configure-aws-credentials@v2
        with:
          role-to-assume: arn:aws:iam::123456789012:role/GitHubActionsRole
          aws-region: ap-northeast-1

      # Alternative (NOT RECOMMENDED): Using access keys
      # Only use this if IAM roles are not available
      # - name: Configure AWS credentials
      #   uses: aws-actions/configure-aws-credentials@v2
      #   with:
      #     aws-access-key-id: ${{ secrets.AWS_ACCESS_KEY_ID }}
      #     aws-secret-access-key: ${{ secrets.AWS_SECRET_ACCESS_KEY }}
      #     aws-region: ap-northeast-1

      - name: Collect resources
        run: arc --html

      - name: Upload results
        uses: actions/upload-artifact@v3
        with:
          name: aws-inventory
          path: output/
```

## Development

For development guidelines, building from source, testing, and contributing to the project, please see [CONTRIBUTING.md](CONTRIBUTING.md).

## License

Apache License 2.0 - see [LICENSE](LICENSE) for details.

## Contributing

Contributions are welcome! Please see [CONTRIBUTING.md](CONTRIBUTING.md) for detailed guidelines on how to contribute to this project.

## Support

- 📖 [Documentation](docs/)
- 🐛 [Issue Tracker](https://github.com/y-miyazaki/arc/issues)
- 💬 [Repository](https://github.com/y-miyazaki/arc)
