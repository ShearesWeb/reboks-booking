data "aws_iam_policy_document" "ecs_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["ecs-tasks.amazonaws.com"]
    }
  }
}

# ──────────────────────────────────────────────
# Task Execution Role (pull image, write logs, read secrets)
# ──────────────────────────────────────────────

resource "aws_iam_role" "task_execution" {
  name               = "${local.env}-app-role-taskexec-${var.project_name}"
  assume_role_policy = data.aws_iam_policy_document.ecs_assume.json
}

resource "aws_iam_role_policy_attachment" "task_execution_managed" {
  role       = aws_iam_role.task_execution.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

data "aws_iam_policy_document" "ssm_read" {
  statement {
    actions = [
      "ssm:GetParameter",
      "ssm:GetParameters",
    ]

    resources = [
      "arn:aws:ssm:${var.aws_region}:${data.aws_caller_identity.current.account_id}:parameter/${local.env}/app/${var.project_name}/*"
    ]
  }
}

resource "aws_iam_role_policy" "task_execution_ssm" {
  name   = "ssm-read"
  role   = aws_iam_role.task_execution.id
  policy = data.aws_iam_policy_document.ssm_read.json
}

# ──────────────────────────────────────────────
# Task Role (application container - minimal)
# ──────────────────────────────────────────────

resource "aws_iam_role" "task" {
  name               = "${local.env}-app-role-task-${var.project_name}"
  assume_role_policy = data.aws_iam_policy_document.ecs_assume.json
}

# Write captcha samples and read the trained model from the dataset bucket.
data "aws_iam_policy_document" "task_s3" {
  statement {
    actions   = ["s3:PutObject", "s3:GetObject"]
    resources = ["${aws_s3_bucket.captcha_dataset.arn}/*"]
  }
}

resource "aws_iam_role_policy" "task_s3" {
  name   = "s3-captcha-dataset-write"
  role   = aws_iam_role.task.id
  policy = data.aws_iam_policy_document.task_s3.json
}

# ──────────────────────────────────────────────
# EventBridge Scheduler Role
# ──────────────────────────────────────────────

data "aws_iam_policy_document" "scheduler_assume" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["scheduler.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "scheduler" {
  name               = "${local.env}-app-role-scheduler-${var.project_name}"
  assume_role_policy = data.aws_iam_policy_document.scheduler_assume.json
}

data "aws_iam_policy_document" "scheduler_ecs" {
  statement {
    actions = ["ecs:RunTask"]

    resources = [
      "arn:aws:ecs:${var.aws_region}:${data.aws_caller_identity.current.account_id}:task-definition/${local.env}-app-ecstask-${var.project_name}:*",
      "arn:aws:ecs:${var.aws_region}:${data.aws_caller_identity.current.account_id}:task-definition/${local.env}-app-ecstask-train-${var.project_name}:*",
    ]
  }

  statement {
    actions = ["iam:PassRole"]

    resources = [
      aws_iam_role.task_execution.arn,
      aws_iam_role.task.arn,
      aws_iam_role.train_task.arn,
    ]
  }
}

resource "aws_iam_role_policy" "scheduler_ecs" {
  name   = "ecs-run-task"
  role   = aws_iam_role.scheduler.id
  policy = data.aws_iam_policy_document.scheduler_ecs.json
}
