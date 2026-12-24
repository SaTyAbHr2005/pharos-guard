# The API and the worker. Build it from the main folder:
#   docker build -f deploy/server.Dockerfile -t pharos-server .
FROM python:3.11.18-slim-trixie@sha256:460ebf263e489b10d56154d7e3f4380623a3dbbb28c1c71d49a0a9766864801d
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
WORKDIR /app
COPY server/requirements.txt .
RUN python -m pip install --only-binary :all: -r requirements.txt
COPY server/src/pharos_server ./pharos_server
RUN useradd --system --no-create-home --uid 10001 pharos
USER 10001
EXPOSE 47615
CMD ["python", "-m", "uvicorn", "pharos_server.api.app:create_app", "--factory", "--host", "0.0.0.0", "--port", "47615", "--no-access-log", "--limit-concurrency", "200"]
