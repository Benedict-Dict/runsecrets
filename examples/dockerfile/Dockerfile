FROM runsecrets:local AS runsecrets

FROM debian:bookworm-slim

COPY --from=runsecrets /runsecrets /runsecrets
COPY app.sh /app.sh
USER 1000:1000
ENTRYPOINT ["/runsecrets"]
CMD ["sh", "/app.sh"]
