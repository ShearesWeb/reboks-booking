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
  # PROBE (2026-09-01): bracket WHEN the late slots appear.
  # Established from 30 prod log streams: there is no ~10s "window flip" (that
  # reading was a court search-order artifact). What is real is a slower effect —
  # tennis 7-9pm on courts 4-8 appeared between 09:00:31 and 10:00:07 on 11-02,
  # and stadium Field 1 gained hours 15-18 between 09:00 and 10:00 on 08-28 (then
  # lost them again by 12:00). The 09:00:31 -> 10:00 window is entirely unsampled.
  #
  # These three waves cut that hour into 15-minute brackets. Each wave logs the
  # full `fire-diag ... available` list for every court, so the FIRST wave that
  # sees the slots dates the release to a 15-minute window. Clustered at the same
  # clock time across days => scheduled/institutional release; scattered => cart-hold
  # expiry or manual staff action. They are live (not dry-run) on purpose: collate
  # skips slot-hours already booked, so a wave only re-fires the gaps and also
  # CAPTURES anything that appeared instead of merely observing it.
  #
  # Cost: 3 extra Fargate tasks/day, ~2 min each. Each posts its own Telegram
  # summary, so expect 6 morning messages instead of 3 while this runs.
  #
  # TO TAKE OFFLINE once the release time is known (expected ~1-2 weeks), delete
  # these three blocks and deploy; or for an instant stop with no deploy:
  #   for w in probe0915 probe0930 probe0945; do \
  #     aws scheduler delete-schedule --group-name default \
  #       --name prd-app-schedule-$w-reboks-booking-bot --region ap-southeast-1; done
  probe0915 = {
    cron         = "cron(10 9 * * ? *)"
    fire_time    = "09:15:00"
    catchup_days = 0
  }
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
