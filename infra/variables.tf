variable "aws_region" {
  description = "AWS region for all resources"
  type        = string
  default     = "ap-southeast-1"
}

variable "container_image_override" {
  description = "Override container image (used on first deploy before ECR image exists)"
  type        = string
  default     = ""
}

variable "ecr_max_image_count" {
  description = "Maximum number of images to keep in ECR"
  type        = number
  default     = 5
}

variable "environment" {
  description = "Target deployment environment"
  type        = string
  default     = "prd"

  validation {
    condition     = contains(["dev", "stg", "prd"], var.environment)
    error_message = "Environment must be dev, stg, or prd."
  }
}

variable "log_retention_days" {
  description = "CloudWatch log retention in days"
  type        = number
  default     = 14
}

variable "project_name" {
  description = "Project name used as the custom-name suffix in resource naming"
  type        = string
  default     = "reboks-booking-bot"
}

variable "schedule_timezone" {
  description = "IANA timezone for EventBridge schedules"
  type        = string
  default     = "Asia/Singapore"
}

variable "schedules" {
  description = "Map of schedule name to config (cron + fire_time)"
  type = map(object({
    cron      = string
    fire_time = string
  }))
  default = {
    morning = {
      cron      = "cron(55 8 * * ? *)"
      fire_time = "09:00:00"
    }
    afternoon = {
      cron      = "cron(55 11 * * ? *)"
      fire_time = "12:00:00"
    }
  }
}

variable "task_cpu" {
  description = "Fargate task CPU units (512 = 0.5 vCPU)"
  type        = number
  default     = 512
}

variable "task_memory" {
  description = "Fargate task memory in MiB"
  type        = number
  default     = 1024
}

variable "train_image_override" {
  description = "Override training container image (used before the train ECR image exists)"
  type        = string
  default     = ""
}

variable "train_task_cpu" {
  description = "Fargate CPU units for the training task (2048 = 2 vCPU)"
  type        = number
  default     = 2048
}

variable "train_task_memory" {
  description = "Fargate memory in MiB for the training task"
  type        = number
  default     = 4096
}

variable "train_threshold" {
  description = "Retrain only when this many NEW captcha samples have accumulated since the last train"
  type        = number
  default     = 500
}

variable "train_schedule_cron" {
  description = "Cron for the threshold-check/train job (the job self-skips when below threshold)"
  type        = string
  default     = "cron(0 3 ? * SUN *)"
}

variable "train_timeout_seconds" {
  description = "Hard wall-clock cap on the training container so it can never run indefinitely"
  type        = number
  default     = 3600
}
