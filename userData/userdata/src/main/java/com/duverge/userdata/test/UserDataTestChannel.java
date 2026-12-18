package com.duverge.userdata.test;

import io.grpc.Grpc;
import io.grpc.ManagedChannel;
import io.grpc.TlsChannelCredentials;

import java.io.IOException;
import java.nio.file.Path;

// Standalone development tools only. Supply a trusted client identity explicitly.
final class UserDataTestChannel {
    private UserDataTestChannel() {}

    static ManagedChannel open() throws IOException {
        String directory = System.getenv("USERDATA_TEST_TLS_DIR");
        if (directory == null || directory.isBlank()) {
            throw new IOException("Set USERDATA_TEST_TLS_DIR to a client certificate directory");
        }
        Path tls = Path.of(directory);
        var credentials = TlsChannelCredentials.newBuilder()
                .trustManager(tls.resolve("ca.pem").toFile())
                .keyManager(tls.resolve("cert.pem").toFile(), tls.resolve("key.pem").toFile())
                .build();
        return Grpc.newChannelBuilderForAddress("userdata", 26530, credentials).build();
    }
}
