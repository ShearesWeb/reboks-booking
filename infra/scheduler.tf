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
    }

    input = jsonencode({
      containerOverrides = [{
        name = "bot"
        environment = [
          {
            name  = "FIRE_TIME"
            value = each.value.fire_time
          },
          {
            name  = "CATCHUP_DAYS"
            value = tostring(each.value.catchup_days)
          },
        ]
      }]
    })

    retry_policy {
      maximum_retry_attempts = 0
    }
  }

  state = "ENABLED"
}
