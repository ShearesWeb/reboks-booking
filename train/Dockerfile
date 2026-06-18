# Build from the train/ directory:  docker build -t <train-ecr>:latest train/
FROM python:3.11-slim

WORKDIR /app

# CPU-only torch (this CNN is tiny; no GPU needed)
RUN pip install --no-cache-dir torch==2.3.1 --index-url https://download.pytorch.org/whl/cpu

COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt

COPY train.py ./

# Hard wall-clock cap: SIGTERM at $TRAIN_TIMEOUT (default 1h), SIGKILL 30s later
# if it ignores it — so a hung/runaway train run can never bill indefinitely.
ENTRYPOINT ["sh", "-c", "exec timeout -k 30 ${TRAIN_TIMEOUT:-3600} python train.py"]
