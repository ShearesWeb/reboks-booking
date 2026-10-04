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

      # START (not HEALTHY): the bot boots once the ocr container has started, not
      # once the model is warm. A broken/slow sidecar must NOT block the whole bot —
      # the OCR cascade already degrades a not-yet-ready svtrv2 to OCR.space/human
      # (never worse than today), and the model warms within the pre-fire window.
      dependsOn = [{
        containerName = "ocr"
        condition     = "START"
      }]

      environment = [
        { name = "TZ", value = var.schedule_timezone },
        { name = "AWS_REGION", value = var.aws_region },
        # Concurrency cap for the fire's searches. REBOKS rate-limits concurrent
        # request volume (an unbounded burst snowballs latency 300ms -> 6s), so
        # this paces it. Tune live by changing the value + `terraform apply` — no
        # code change. Back to 6 (the proven-fast zone): the 2026-08-20 09:00 fire
        # ran at 8 and REBOKS throttled the burst — search latency snowballed
        # 300ms -> 7.7s and only 18/156 booked, so 8 was worse, not better. Watch
        # "search peak N/6 concurrent" + search-timing; if 6 still snowballs,
        # experiment LOWER, never higher.
        { name = "REBOKS_MAX_CONCURRENT_SEARCHES", value = "6" },
        # Fire-time connection warming is DISABLED (0). The 2026-07-31 run showed
        # it starved the prime's initial search GET (4.8s vs ~0.3s) because it
        # fires concurrently with that GET, not during the OCR dead time. Kept at
        # 0 pending a corrected design (warm strictly during the OCR window).
        { name = "REBOKS_FIRE_WARM_COUNT", value = "0" },
        # One search per venue (docs/superpowers/specs/2026-09-29-one-search-per-venue-design.md):
        # these venues' courts are searched with ONE empty-court-filter search and
        # booked with ONE add-to-cart. Empty = per-court everywhere (rollback).
        { name = "REBOKS_VENUE_SEARCH", value = "Kent Ridge - Outdoor Tennis Courts" },
        # Selects the runtime OCR tier. With the sidecar as a START (not HEALTHY)
        # dependency, flipping this to "ocrspace" is a genuine env-only rollback:
        # a bad sidecar degrades through the cascade instead of blocking the bot.
        { name = "OCR_ENGINE", value = "svtrv2" },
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
    },
    {
      name              = "ocr"
      image             = "${aws_ecr_repository.ocr_sidecar.repository_url}:latest"
      essential         = false
      memoryReservation = 1024
      environment       = [{ name = "OCR_SIDECAR_PORT", value = "8760" }]
      healthCheck = {
        command     = ["CMD-SHELL", "curl -sf http://127.0.0.1:8760/healthz || exit 1"]
        interval    = 10
        timeout     = 5
        retries     = 3
        startPeriod = 40
      }
      logConfiguration = {
        logDriver = "awslogs"
        options = {
          "awslogs-group"         = aws_cloudwatch_log_group.bot.name
          "awslogs-region"        = var.aws_region
          "awslogs-stream-prefix" = "ocr"
        }
      }
    }
  ])

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "X86_64"
  }
}

resource "aws_cloudwatch_log_group" "bot" {
  name              = "/ecs/${local.env}-app-loggroup-${var.project_name}"
  retention_in_days = var.log_retention_days
}
