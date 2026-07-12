aws_region   = "ap-southeast-1"
environment  = "prd"
project_name = "reboks-booking-bot"

# Empty: the task definition points at the ECR :latest image. Only set this to
# a bootstrap image (e.g. hello-world) on the very first deploy, before any app
# image exists in ECR — leaving it set would point the schedules at a no-op
# container on the next Terraform apply.
container_image_override = ""

# Fargate sizing (0.5 vCPU, 1 GB — Go binary + bundled headless Chromium for chromedp)
task_cpu    = 512
task_memory = 1024

# Schedule in Asia/Singapore timezone
schedule_timezone = "Asia/Singapore"
schedules = {
  morning = {
    cron         = "cron(55 8 * * ? *)"
    fire_time    = "09:00:00"
    catchup_days = 0
  }
  afternoon = {
    cron         = "cron(55 11 * * ? *)"
    fire_time    = "12:00:00"
    catchup_days = 7
  }
}

log_retention_days  = 14
ecr_max_image_count = 5
