output "captcha_dataset_bucket" {
  description = "S3 bucket holding labeled captcha training samples"
  value       = aws_s3_bucket.captcha_dataset.bucket
}

output "ecr_repository_url" {
  description = "ECR repository URL for docker build and push"
  value       = aws_ecr_repository.bot.repository_url
}

output "train_ecr_repository_url" {
  description = "ECR repository URL for the training image"
  value       = aws_ecr_repository.train.repository_url
}

output "ecs_cluster_name" {
  description = "ECS cluster name for manual task runs"
  value       = aws_ecs_cluster.main.name
}

output "log_group_name" {
  description = "CloudWatch log group for viewing task output"
  value       = aws_cloudwatch_log_group.bot.name
}

output "schedule_arns" {
  description = "EventBridge schedule ARNs by name"
  value       = { for k, v in aws_scheduler_schedule.booking : k => v.arn }
}

output "task_definition_arn" {
  description = "ECS task definition ARN"
  value       = aws_ecs_task_definition.bot.arn
}
