locals {
  env = var.environment

  container_image = (
    var.container_image_override != ""
    ? var.container_image_override
    : "${aws_ecr_repository.bot.repository_url}:latest"
  )

  ssm_secrets = toset([
    "NUS_USERNAME",
    "NUS_PASSWORD",
    "DATABASE_URL",
    "TELEGRAM_BOT_TOKEN",
  ])

  ssm_params = toset([
    "TELEGRAM_CHAT_ID",
    "TELEGRAM_LINKED_CHAT_ID",
  ])
}
