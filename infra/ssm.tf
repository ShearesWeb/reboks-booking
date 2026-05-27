resource "aws_ssm_parameter" "secret" {
  for_each = local.ssm_secrets

  name  = "/${local.env}/app/${var.project_name}/${each.key}"
  type  = "SecureString"
  value = "placeholder"

  lifecycle {
    ignore_changes = [value]
  }
}

resource "aws_ssm_parameter" "param" {
  for_each = local.ssm_params

  name  = "/${local.env}/app/${var.project_name}/${each.key}"
  type  = "String"
  value = "placeholder"

  lifecycle {
    ignore_changes = [value]
  }
}
