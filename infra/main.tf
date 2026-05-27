# ──────────────────────────────────────────────
# VPC (existing)
# ──────────────────────────────────────────────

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

# ──────────────────────────────────────────────
# ECR
# ──────────────────────────────────────────────

resource "aws_ecr_repository" "bot" {
  name                 = "${local.env}-app-ecr-${var.project_name}"
  image_tag_mutability = "MUTABLE"
  force_delete         = true

  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }
}

resource "aws_ecr_lifecycle_policy" "bot" {
  repository = aws_ecr_repository.bot.name

  policy = jsonencode({
    rules = [
      {
        rulePriority = 1
        description  = "Keep last ${var.ecr_max_image_count} images"
        selection = {
          tagStatus   = "any"
          countType   = "imageCountMoreThan"
          countNumber = var.ecr_max_image_count
        }
        action = {
          type = "expire"
        }
      }
    ]
  })
}

# ──────────────────────────────────────────────
# ECS
# ──────────────────────────────────────────────

resource "aws_ecs_cluster" "main" {
  name = "${local.env}-app-ecscluster-${var.project_name}"

  setting {
    name  = "containerInsights"
    value = "disabled"
  }
}

resource "aws_ecs_task_definition" "bot" {
  family                   = "${local.env}-app-ecstask-${var.project_name}"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = var.task_cpu
  memory                   = var.task_memory
  execution_role_arn       = aws_iam_role.task_execution.arn
  task_role_arn            = aws_iam_role.task.arn

  container_definitions = jsonencode([
    {
      name        = "bot"
      image       = local.container_image
      essential   = true
      stopTimeout = 30

      environment = [
        { name = "NODE_ENV", value = "production" },
      ]

      secrets = concat(
        [for key in local.ssm_secrets : {
          name      = key
          valueFrom = aws_ssm_parameter.secret[key].arn
        }],
        [for key in local.ssm_params : {
          name      = key
          valueFrom = aws_ssm_parameter.param[key].arn
        }],
      )

      logConfiguration = {
        logDriver = "awslogs"
        options = {
          "awslogs-group"         = aws_cloudwatch_log_group.bot.name
          "awslogs-region"        = var.aws_region
          "awslogs-stream-prefix" = "bot"
        }
      }
    }
  ])

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "X86_64"
  }
}

# ──────────────────────────────────────────────
# CloudWatch Logs
# ──────────────────────────────────────────────

resource "aws_cloudwatch_log_group" "bot" {
  name              = "/ecs/${local.env}-app-loggroup-${var.project_name}"
  retention_in_days = var.log_retention_days
}

# ──────────────────────────────────────────────
# SSM Parameter Store
# ──────────────────────────────────────────────

resource "aws_ssm_parameter" "secret" {
  for_each = local.ssm_secrets

  name  = "/${local.env}/app/${var.project_name}/${each.key}"
  type  = "SecureString"
  value = "placeholder"

  lifecycle {
    ignore_changes = [value]
  }
}

resource "aws_ssm_parameter" "param" {
  for_each = local.ssm_params

  name  = "/${local.env}/app/${var.project_name}/${each.key}"
  type  = "String"
  value = "placeholder"

  lifecycle {
    ignore_changes = [value]
  }
}

# ──────────────────────────────────────────────
# EventBridge Scheduler
# ──────────────────────────────────────────────

resource "aws_scheduler_schedule" "booking" {
  for_each = var.schedules

  name       = "${local.env}-app-schedule-${each.key}-${var.project_name}"
  group_name = "default"

  flexible_time_window {
    mode = "OFF"
  }

  schedule_expression          = each.value.cron
  schedule_expression_timezone = var.schedule_timezone

  target {
    arn      = aws_ecs_cluster.main.arn
    role_arn = aws_iam_role.scheduler.arn

    ecs_parameters {
      task_definition_arn = "arn:aws:ecs:${var.aws_region}:${data.aws_caller_identity.current.account_id}:task-definition/${aws_ecs_task_definition.bot.family}"
      task_count          = 1
      launch_type         = "FARGATE"
      platform_version    = "LATEST"

      network_configuration {
        subnets          = data.aws_subnets.web.ids
        security_groups  = [aws_security_group.task.id]
        assign_public_ip = true
      }

      overrides {
        container_override {
          name = "bot"

          environment {
            key   = "FIRE_TIME"
            value = each.value.fire_time
          }
        }
      }
    }

    retry_policy {
      maximum_retry_attempts = 0
    }
  }

  state = "ENABLED"
}
