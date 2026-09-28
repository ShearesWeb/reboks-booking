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
  # CART-EXPIRY WAVES (2026-09-28, from 14 days of 09:15/09:30/09:45/10:00 probes).
  # REBOKS auto-releases an unpaid cart item ~33-34 min after it was added
  # (measured directly). On days a club holds tennis courts 9-13 by advance block
  # (NUS Tennis Mon/Wed, Medical Club Thu), courts 4-8 7-9pm are held at 09:00 and
  # come back together when that hold expires: first seen at 09:30:03 (Nov 19),
  # 09:30:07 (Nov 18) and 09:45:07 (Nov 16). These two waves catch that release;
  # collate skips slot-hours already booked, so each only re-fires the gaps.
  # The 09:15 and 10:00 waves booked nothing in 14 days and were removed.
  # Keys keep their old names so Terraform doesn't recreate these schedules.
  #
  # Instant stop without a deploy:
  #   for w in probe0930 probe0945; do aws scheduler delete-schedule --group-name default \
  #     --name prd-app-schedule-$w-reboks-booking-bot --region ap-southeast-1; done
  probe0930 = {
    cron         = "cron(25 9 * * ? *)"
    fire_time    = "09:30:00"
    catchup_days = 0
  }
  probe0945 = {
    cron         = "cron(40 9 * * ? *)"
    fire_time    = "09:45:00"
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
