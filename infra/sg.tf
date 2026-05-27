resource "aws_security_group" "task" {
  name_prefix = "${local.env}-app-sg-${var.project_name}-"
  vpc_id      = data.aws_vpcs.main.ids[0]
  description = "Fargate task - egress only"

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
    description = "Allow all outbound"
  }

  lifecycle {
    create_before_destroy = true
  }

  tags = {
    Name = "${local.env}-app-sg-${var.project_name}"
  }
}
