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

# Explicit egress to the Supabase transaction (5432) and session (6543) poolers.
# Redundant with the allow-all rule above today, but documents the DB dependency
# and keeps the bot reachable if egress is ever tightened.
resource "aws_security_group_rule" "supabase_pooler_egress" {
  for_each = toset(["5432", "6543"])

  type              = "egress"
  security_group_id = aws_security_group.task.id
  protocol          = "tcp"
  from_port         = tonumber(each.value)
  to_port           = tonumber(each.value)
  cidr_blocks       = ["0.0.0.0/0"]
  description       = "Supabase pooler ${each.value}"
}
