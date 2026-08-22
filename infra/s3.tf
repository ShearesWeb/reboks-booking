# S3 mirror of the SVTRv2 checkpoint. The sidecar image build pulls the weights
# from this bucket (which we own) instead of the third-party Google Drive folder
# that gdown fetches at build time. The deploy pipeline copies the checkpoint out
# of here into the build context before `docker build`; scripts/captcha-eval/setup.sh
# still gdowns as a fallback when the file is absent, so an empty or unavailable
# bucket degrades to today's behaviour rather than breaking the build.
#
# One-time setup, after `terraform apply` creates the bucket (from the repo root):
#   aws s3 cp scripts/captcha-eval/ckpt/svtrv2_b_en/best.pth \
#     s3://<model_artifacts_bucket>/svtrv2_b_en/best.pth
#   aws s3 cp scripts/captcha-eval/ckpt/svtrv2_b_en/svtrv2_smtr_gtc_rctc.csv \
#     s3://<model_artifacts_bucket>/svtrv2_b_en/svtrv2_smtr_gtc_rctc.csv

resource "aws_s3_bucket" "model_artifacts" {
  bucket = "${local.env}-app-${var.project_name}-models-${data.aws_caller_identity.current.account_id}"
}

resource "aws_s3_bucket_public_access_block" "model_artifacts" {
  bucket                  = aws_s3_bucket.model_artifacts.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

# Versioned: the checkpoint is a pinned artifact; keep history so a bad overwrite
# is recoverable.
resource "aws_s3_bucket_versioning" "model_artifacts" {
  bucket = aws_s3_bucket.model_artifacts.id
  versioning_configuration {
    status = "Enabled"
  }
}

output "model_artifacts_bucket" {
  description = "S3 bucket holding the mirrored SVTRv2 checkpoint (upload target)."
  value       = aws_s3_bucket.model_artifacts.bucket
}
