FROM python:3.12-slim
RUN pip install --no-cache-dir eth-account==0.13.4 ckzg requests
WORKDIR /app
COPY send_blobs.py .
CMD ["python3", "send_blobs.py"]
