locals {
  env = var.environment

  container_image = (
    var.container_image_override != ""
    ? var.container_image_override
    : "${aws_ecr_repository.bot.repository_url}:latest"
  )

  train_container_image = (
    var.train_image_override != ""
    ? var.train_image_override
    : "${aws_ecr_repository.train.repository_url}:latest"
  )

  ssm_secrets = toset([
    "NUS_USERNAME",
    "NUS_PASSWORD",
    "SUPABASE_SERVICE_KEY",
    "TELEGRAM_BOT_TOKEN",
  ])

  ssm_params = toset([
    "SUPABASE_URL",
    "TELEGRAM_CHAT_ID",
    "TELEGRAM_LINKED_CHAT_ID",
  ])
}
