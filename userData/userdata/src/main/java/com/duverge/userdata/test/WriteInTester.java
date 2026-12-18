package com.duverge.userdata.test;

import com.example.userdata.grpc.UserDataServiceGrpc;
import com.example.userdata.grpc.UserRegistrationRequest;
import com.example.userdata.grpc.UserRegistrationResponse;

import io.grpc.ManagedChannel;

public class WriteInTester {

    public static void main(String[] args) throws java.io.IOException {

        ManagedChannel channel = UserDataTestChannel.open();

        UserDataServiceGrpc.UserDataServiceBlockingStub stub =
                UserDataServiceGrpc.newBlockingStub(channel);

        UserRegistrationRequest request =
                UserRegistrationRequest.newBuilder()
                        .setAccountId("lin")
                        .setPassword("123")
                        .build();

        UserRegistrationResponse response =
                stub.userRegistration(request);

        System.out.println("result = " + response.getResult());

        channel.shutdown();
    }
}