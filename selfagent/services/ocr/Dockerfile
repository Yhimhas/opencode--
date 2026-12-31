FROM node:24-trixie-slim
WORKDIR /app
RUN apt-get update && apt-get install -y --no-install-recommends python3-venv libgomp1 ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY requirements.txt ./
RUN python3 -m venv .venv && .venv/bin/python -m pip install --no-cache-dir --only-binary=:all: -r requirements.txt
COPY *.ts worker.py ./
USER node
EXPOSE 3000
CMD ["node", "server.ts"]
