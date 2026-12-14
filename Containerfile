FROM docker.io/library/debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends \
    latexmk texlive-latex-base texlive-latex-recommended texlive-latex-extra \
    texlive-fonts-recommended texlive-bibtex-extra biber \
    texlive-lang-spanish lmodern texlive-plain-generic ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY compile.sh /usr/local/bin/compile-job
RUN chmod 0555 /usr/local/bin/compile-job
ENTRYPOINT ["/usr/local/bin/compile-job"]
