# The host the tests run the template on, as devopsy-server sets one up:
# Debian 13, Docker from docker.com with buildx and compose, sshd, the deploy user
# in the docker group. Run privileged with a volume on /var/lib/docker;
# its own dockerd starts with it. Nothing of the developer's Docker is
# touched: the template's networks have fixed names (traefik, tunnel).
# jq is Debian's, as devopsy-server installs it for lib/vet; lib/vet.jq's
# own tests also run on jq 1.6, Debian 12's, the floor, and on the
# latest, both in /opt (jq-1.6, jq-1.8.1).

# Debian 12's jq and the libraries it links.
FROM debian:bookworm AS jq16
RUN apt-get update -q \
 && apt-get install -yq --no-install-recommends jq \
 && mkdir /out && cp /usr/bin/jq /out/ && cp -L $(dpkg -L libjq1 libonig5 | grep '\.so\.[0-9]*$') /out/

FROM debian:trixie
RUN apt-get update -q \
 && apt-get install -yq --no-install-recommends ca-certificates curl gnupg openssh-server openssh-client git iproute2 procps bind9-dnsutils jq \
 && install -m 0755 -d /etc/apt/keyrings \
 && curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc \
 && echo "deb [signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian trixie stable" >/etc/apt/sources.list.d/docker.list \
 && apt-get update -q \
 && apt-get install -yq --no-install-recommends docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin \
 && rm -rf /var/lib/apt/lists/* \
 && useradd -m -s /bin/sh -G docker devopsy \
 && install -d -m 700 -o devopsy -g devopsy /home/devopsy/.ssh \
 && mkdir -p /run/sshd
COPY --from=jq16 /out /opt/jq-1.6
COPY --from=ghcr.io/jqlang/jq:1.8.1 /jq /opt/jq-1.8.1/jq
RUN printf '#!/bin/sh\nLD_LIBRARY_PATH=/opt/jq-1.6 exec /opt/jq-1.6/jq "$@"\n' >/usr/local/bin/jq-1.6 \
 && ln -s /opt/jq-1.8.1/jq /usr/local/bin/jq-1.8.1 && chmod 755 /usr/local/bin/jq-1.6
COPY daemon.json /etc/docker/daemon.json
COPY entrypoint /usr/local/bin/entrypoint
ENTRYPOINT ["/usr/local/bin/entrypoint"]
