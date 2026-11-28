# Minimal runtime image for the MetaWeave service.
#
# The binary is built on the developer machine with CGO disabled by
# cross-compilation, so the image needs no libc or shell.
FROM scratch

COPY metaweave /metaweave

EXPOSE 8080
ENTRYPOINT ["/metaweave"]
CMD ["serve"]
