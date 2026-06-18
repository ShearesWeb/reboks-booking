# Labeled captcha training samples (image + human-typed code), written by the
# bot task. Source for a future local CNN that replaces the manual Telegram solve.
# Bucket names are globally unique; the env+project pair keeps this distinct.
resource "aws_s3_bucket" "captcha_dataset" {
  bucket = "${local.env}-app-s3-${var.project_name}"

  tags = {
    Name = "${local.env}-app-s3-${var.project_name}"
  }
}

resource "aws_s3_bucket_public_access_block" "captcha_dataset" {
  bucket = aws_s3_bucket.captcha_dataset.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "captcha_dataset" {
  bucket = aws_s3_bucket.captcha_dataset.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}
