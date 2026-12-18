package com.duverge.userdata.test;

import com.example.userdata.grpc.UserDataServiceGrpc;

import io.grpc.ManagedChannel;

public class GrpcTester {

    public static void main(String[] args) throws java.io.IOException {

        ManagedChannel channel = UserDataTestChannel.open();

        UserDataServiceGrpc.UserDataServiceBlockingStub stub =
                UserDataServiceGrpc.newBlockingStub(channel);

        System.out.println("gRPC connected!");

        channel.shutdown();
    }
}