aws_region   = "ap-southeast-1"
environment  = "prd"
project_name = "reboks-booking-bot"

# Empty: the task definition points at the ECR :latest image. Only set this to
# a bootstrap image (e.g. hello-world) on the very first deploy, before any app
# image exists in ECR — leaving it set would point the schedules at a no-op
# container on the next Terraform apply.
container_image_override = ""

# Fargate sizing (2 vCPU, 4 GB — Go binary + bundled headless Chromium for chromedp,
# plus the co-located OCR sidecar container)
task_cpu    = 2048 # 2 vCPU (was 512)
task_memory = 4096 # 4 GB   (was 1024)

# Schedule in Asia/Singapore timezone
schedule_timezone = "Asia/Singapore"
schedules = {
  morning = {
    cron         = "cron(55 8 * * ? *)"
    fire_time    = "09:00:00"
    catchup_days = 0
  }
  # EXPERIMENT (2026-08-28): tennis evening slots (7-9pm) release at a variable
  # time — sometimes after the 09:00 fire, before the 12:00 wave. This third wave
  # takes a second shot at the freshly-opened target date at 10:00 to see whether
  # tennis has released by then. catchup_days=0 keeps it a lean re-try of the same
  # target date the 09:00 wave hit; collate skips slot-hours already booked, so it
  # only re-fires the gaps (mainly tennis) and never touches confirmed bookings.
  #
  # TO TAKE OFFLINE once we know the answer, either:
  #   - clean (permanent): delete this block, then deploy; OR
  #   - instant (no deploy): aws scheduler delete-schedule --group-name default \
  #       --name prd-app-schedule-midmorning-reboks-booking-bot --region ap-southeast-1
  #     (a later terraform apply would recreate it until this block is also removed)
  midmorning = {
    cron         = "cron(55 9 * * ? *)"
    fire_time    = "10:00:00"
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
