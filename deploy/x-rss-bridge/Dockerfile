FROM python:3.12-slim

RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY server.py .
RUN useradd -u 1000 -m -s /usr/sbin/nologin appuser
USER 1000

EXPOSE 1201
ENTRYPOINT ["python3", "/app/server.py"]
