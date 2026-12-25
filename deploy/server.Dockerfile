# The API and the worker. Build it from the main folder:
#   docker build -f deploy/server.Dockerfile -t pharos-server .
FROM python:3.11.18-slim-trixie@sha256:460ebf263e489b10d56154d7e3f4380623a3dbbb28c1c71d49a0a9766864801d
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 ORT_DISABLE_TELEMETRY=1
# The model that looks for orders in a text. scripts/get_model.py has the same hashes.
ADD --checksum=sha256:5e4511b71f5010358ea714c3dd829187f3c11f3dbbf7f59bf5746b74ed804ef7 --chmod=444 \
    https://huggingface.co/Horizon-Labs/prompt-injection-guard-small/resolve/e06f9626dc214338093993e1ac7a6bc687b1a555/onnx/model_quantized.onnx /models/orders/model.onnx
ADD --checksum=sha256:d7b0f29200689f4cfd05500ca27aefde6b640efed487b8d9f8f7005beeac61b1 --chmod=444 \
    https://huggingface.co/Horizon-Labs/prompt-injection-guard-small/resolve/e06f9626dc214338093993e1ac7a6bc687b1a555/tokenizer.json /models/orders/tokenizer.json
ADD --checksum=sha256:cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30 --chmod=444 \
    https://huggingface.co/Horizon-Labs/prompt-injection-guard-small/resolve/e06f9626dc214338093993e1ac7a6bc687b1a555/LICENSE /models/orders/LICENSE
ADD --checksum=sha256:5ffe2383027c7510933df2e7055440edde8c96b67b7a58fb477f9632c72b9c14 --chmod=444 \
    https://huggingface.co/Horizon-Labs/prompt-injection-guard-small/resolve/e06f9626dc214338093993e1ac7a6bc687b1a555/NOTICE /models/orders/NOTICE
# The lines above also give their mode to the folders. Nobody could open those.
RUN chmod 755 /models /models/orders
WORKDIR /app
COPY server/requirements.txt .
RUN python -m pip install --only-binary :all: -r requirements.txt
COPY server/src/pharos_server ./pharos_server
RUN useradd --system --no-create-home --uid 10001 pharos
USER 10001
EXPOSE 47615
CMD ["python", "-m", "uvicorn", "pharos_server.api.app:create_app", "--factory", "--host", "0.0.0.0", "--port", "47615", "--no-access-log", "--limit-concurrency", "200"]
