FROM docker.io/library/debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
# Full TeX Live: all collections (languages, fonts, pictures/TikZ, science,
# bibtex/biber, generators, ...). latexmk is a separate Debian package and is
# installed explicitly. No shell escape is granted at runtime (see compile.sh).
RUN apt-get update && apt-get install -y --no-install-recommends \
    texlive-full latexmk ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY compile.sh /usr/local/bin/compile-job
RUN chmod 0555 /usr/local/bin/compile-job
ENTRYPOINT ["/usr/local/bin/compile-job"]
