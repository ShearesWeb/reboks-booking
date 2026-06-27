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
    "DB_PASSWORD",
    "TELEGRAM_BOT_TOKEN",
    "OCR_API_KEY",
  ])

  ssm_params = toset([
    "PROJECT_REF",
    "TELEGRAM_CHAT_ID",
    "TELEGRAM_LINKED_CHAT_ID",
    "OCR_ENABLED",
    "OCR_FALLBACK_CHAT_IDS",
  ])
}
