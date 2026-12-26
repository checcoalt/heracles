# The heracles/network image, which every network, proxy and dns node runs: FRR
# compiled from a pinned upstream tag, and Debian's packages for everything else
# their generated scripts call. A node that runs FRR (static routes or a routing
# block) writes /etc/frr/frr.conf from its script and starts the daemons with
# /usr/lib/frr/frrinit.sh.
#
# FRR is compiled instead of installed from apt: the Debian daemons are built
# with libcap and need capabilities a network node does not have. Built with
# --disable-capabilities and run as root, they need only NET_ADMIN and NET_RAW.
#
# Two stages: the builder compiles FRR; the runtime carries the tools, FRR's
# installed tree, its license and the shared libraries it links against.
#
# Every pinned input is an ARG; [deployment.images.network.build_args] in config.toml
# overrides any of them.

# The Debian base of both stages, by index digest.
ARG DEBIAN_IMAGE=debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
# The FRR release tag, and the commit it must resolve to.
ARG FRR_VERSION=frr-10.7.1
ARG FRR_COMMIT=f8c0b08dcb0c78f9e42b9b86ae70b049e4e617c1

FROM ${DEBIAN_IMAGE} AS builder

RUN apt-get update \
    && apt-get install --yes --no-install-recommends \
        autoconf \
        automake \
        bison \
        build-essential \
        ca-certificates \
        flex \
        gawk \
        git \
        install-info \
        libc-ares-dev \
        libelf-dev \
        libjson-c-dev \
        libprotobuf-c-dev \
        libreadline-dev \
        libtool \
        libyang-dev \
        make \
        pkg-config \
        protobuf-c-compiler \
        python3-dev \
        texinfo \
    && rm -rf /var/lib/apt/lists/*

# The source at the pinned tag, refused unless it is the pinned commit.
ARG FRR_VERSION
ARG FRR_COMMIT
RUN git clone --depth 1 --branch "${FRR_VERSION}" https://github.com/FRRouting/frr.git /src \
    && test "$(git -C /src rev-parse HEAD)" = "${FRR_COMMIT}"

WORKDIR /src

# Paths match Debian's own package (/etc/frr, /var/run/frr, /usr/lib/frr), so
# the generated script and vtysh find FRR where a packaged one lives. The
# disabled features need libraries or privileges no scenario uses.
RUN ./bootstrap.sh \
    && ./configure \
        --prefix=/usr \
        --sysconfdir=/etc/frr \
        --localstatedir=/var/run/frr \
        --sbindir=/usr/lib/frr \
        --disable-capabilities \
        --enable-user=root \
        --enable-group=root \
        --enable-vty-group=root \
        --disable-doc \
        --disable-grpc \
        --disable-pim6d \
        --disable-rpki \
        --disable-scripting \
        --disable-snmp \
    && make -j"$(nproc)" \
    && make install-strip DESTDIR=/out \
    && rm -rf /out/usr/include \
    && find /out -name '*.la' -delete \
    && install -D -m 0644 tools/etc/frr/daemons /out/etc/frr/daemons \
    && install -D -m 0644 tools/etc/frr/vtysh.conf /out/etc/frr/vtysh.conf \
    && touch /out/etc/frr/frr.conf

# The Debian packages owning the shared libraries the installed binaries and
# modules load, found by soname, for the runtime stage to install by name.
RUN find /out -type f \( -perm -u+x -o -name '*.so*' \) \
        -exec env LD_LIBRARY_PATH=/out/usr/lib ldd {} + 2>/dev/null \
        | awk '$2 == "=>" && $3 ~ /^\// && $3 !~ /^\/out\// { print $1 }' \
        | sort -u \
        | xargs -r dpkg -S \
        | grep -v '^diversion by' \
        | cut -d: -f1 \
        | tr ',' '\n' \
        | tr -d ' ' \
        | sort -u > /out-packages \
    && test -s /out-packages

FROM ${DEBIAN_IMAGE}

# What the scripts call (ip, bridge and tc of iproute2, iptables, wg-quick, dnsmasq,
# socat), and the tools to look at the network from the node itself.
RUN apt-get update \
    && apt-get install --yes --no-install-recommends \
        dnsmasq \
        iproute2 \
        iptables \
        socat \
        wireguard-tools \
        arping \
        bind9-dnsutils \
        curl \
        iputils-ping \
        tcpdump \
        traceroute \
    && rm -rf /var/lib/apt/lists/*

# The shared libraries the FRR binaries link against.
COPY --from=builder /out-packages /tmp/frr-packages
RUN apt-get update \
    && xargs -a /tmp/frr-packages apt-get install --yes --no-install-recommends \
    && rm -rf /var/lib/apt/lists/* /tmp/frr-packages

COPY --from=builder /out/ /
COPY --from=builder /src/COPYING /usr/share/doc/frr/COPYING

# FRR's names for the route protocols it installs (proto static/ospf/bgp...),
# so `ip route` inside a router shows them instead of bare numbers.
COPY --from=builder /src/tools/etc/iproute2/rt_protos.d/frr.conf /etc/iproute2/rt_protos.d/frr.conf

RUN mkdir -p /var/log/frr /var/run/frr && ldconfig
