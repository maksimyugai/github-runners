FROM denoland/deno:2.1.4
WORKDIR /app
COPY deno.json .
COPY src/ src/
CMD ["run", "-A", "src/server.ts"]
