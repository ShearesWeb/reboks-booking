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
  description = "Map of schedule name to config (cron + fire_time + catchup_days)"
  type = map(object({
    cron         = string
    fire_time    = string
    catchup_days = number
  }))
  default = {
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
