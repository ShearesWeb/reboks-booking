# TRANSITIONAL: the captcha-dataset bucket is being removed along with the OCR
# pipeline. Terraform stored force_destroy=false, so a non-empty bucket can't be
# destroyed. This pass flips force_destroy=true (in-place); a follow-up removes
# the file entirely so Terraform empties and deletes the bucket.
resource "aws_s3_bucket" "captcha_dataset" {
  bucket        = "${local.env}-app-s3-${var.project_name}"
  force_destroy = true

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
