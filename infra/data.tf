data "aws_caller_identity" "current" {}

data "aws_vpcs" "main" {
  filter {
    name   = "tag:Project"
    values = ["vpcsg"]
  }
}

data "aws_subnets" "web" {
  filter {
    name   = "vpc-id"
    values = data.aws_vpcs.main.ids
  }

  filter {
    name   = "tag:Zone"
    values = ["web"]
  }
}
