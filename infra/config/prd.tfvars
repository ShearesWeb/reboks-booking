aws_region   = "ap-southeast-1"
environment  = "prd"
project_name = "reboks-booking-bot"

# Set to "" after first app deploy pushes a real image to ECR
container_image_override = "public.ecr.aws/docker/library/hello-world:latest"

# Fargate sizing (0.5 vCPU, 1 GB — Go binary + bundled headless Chromium for chromedp)
task_cpu    = 512
task_memory = 1024

# Schedule in Asia/Singapore timezone
schedule_timezone = "Asia/Singapore"
schedules = {
  morning = {
    cron      = "cron(55 8 * * ? *)"
    fire_time = "09:00:00"
  }
  afternoon = {
    cron      = "cron(55 11 * * ? *)"
    fire_time = "12:00:00"
  }
}

log_retention_days  = 14
ecr_max_image_count = 5
