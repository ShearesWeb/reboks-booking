# ──────────────────────────────────────────────
# Captcha CNN training: a Fargate task that pulls labeled samples from S3, trains
# a model, and uploads model.onnx back to S3. A weekly EventBridge schedule runs
# it, but the container self-skips unless TRAIN_THRESHOLD new samples have piled
# up since the last train — so it's a cheap threshold check most weeks.
# ──────────────────────────────────────────────

resource "aws_ecr_repository" "train" {
  name                 = "${local.env}-app-ecr-train-${var.project_name}"
  image_tag_mutability = "MUTABLE"
  force_delete         = true

  image_scanning_configuration {
    scan_on_push = true
  }

  encryption_configuration {
    encryption_type = "AES256"
  }
}

resource "aws_ecr_lifecycle_policy" "train" {
  repository = aws_ecr_repository.train.name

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

resource "aws_cloudwatch_log_group" "train" {
  name              = "/ecs/${local.env}-app-loggroup-train-${var.project_name}"
  retention_in_days = var.log_retention_days
}

# ──────────────────────────────────────────────
# Training Task Role: read samples + read/write model & marker in the bucket
# ──────────────────────────────────────────────

resource "aws_iam_role" "train_task" {
  name               = "${local.env}-app-role-traintask-${var.project_name}"
  assume_role_policy = data.aws_iam_policy_document.ecs_assume.json
}

data "aws_iam_policy_document" "train_task_s3" {
  statement {
    actions   = ["s3:ListBucket"]
    resources = [aws_s3_bucket.captcha_dataset.arn]
  }

  statement {
    actions   = ["s3:GetObject", "s3:PutObject"]
    resources = ["${aws_s3_bucket.captcha_dataset.arn}/*"]
  }
}

resource "aws_iam_role_policy" "train_task_s3" {
  name   = "s3-captcha-dataset-rw"
  role   = aws_iam_role.train_task.id
  policy = data.aws_iam_policy_document.train_task_s3.json
}

# ──────────────────────────────────────────────
# Training Task Definition
# ──────────────────────────────────────────────

resource "aws_ecs_task_definition" "train" {
  family                   = "${local.env}-app-ecstask-train-${var.project_name}"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = var.train_task_cpu
  memory                   = var.train_task_memory
  execution_role_arn       = aws_iam_role.task_execution.arn
  task_role_arn            = aws_iam_role.train_task.arn

  container_definitions = jsonencode([
    {
      name        = "train"
      image       = local.train_container_image
      essential   = true
      stopTimeout = 30

      environment = [
        { name = "AWS_REGION", value = var.aws_region },
        { name = "CAPTCHA_LOG_S3_BUCKET", value = aws_s3_bucket.captcha_dataset.bucket },
        { name = "CAPTCHA_LOG_S3_PREFIX", value = "captcha" },
        { name = "MODEL_S3_KEY", value = "models/model.onnx" },
        { name = "MARKER_S3_KEY", value = "models/last_trained.json" },
        { name = "TRAIN_THRESHOLD", value = tostring(var.train_threshold) },
        { name = "TRAIN_TIMEOUT", value = tostring(var.train_timeout_seconds) },
      ]

      logConfiguration = {
        logDriver = "awslogs"
        options = {
          "awslogs-group"         = aws_cloudwatch_log_group.train.name
          "awslogs-region"        = var.aws_region
          "awslogs-stream-prefix" = "train"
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
# Weekly threshold-check / train schedule
# ──────────────────────────────────────────────

resource "aws_scheduler_schedule" "train" {
  name       = "${local.env}-app-schedule-train-${var.project_name}"
  group_name = "default"

  flexible_time_window {
    mode = "OFF"
  }

  schedule_expression          = var.train_schedule_cron
  schedule_expression_timezone = var.schedule_timezone

  target {
    arn      = aws_ecs_cluster.main.arn
    role_arn = aws_iam_role.scheduler.arn

    ecs_parameters {
      task_definition_arn = "arn:aws:ecs:${var.aws_region}:${data.aws_caller_identity.current.account_id}:task-definition/${aws_ecs_task_definition.train.family}"
      task_count          = 1
      launch_type         = "FARGATE"
      platform_version    = "LATEST"

      network_configuration {
        subnets          = data.aws_subnets.web.ids
        security_groups  = [aws_security_group.task.id]
        assign_public_ip = true
      }
    }

    retry_policy {
      maximum_retry_attempts = 0
    }
  }

  state = "ENABLED"
}
