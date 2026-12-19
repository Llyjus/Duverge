package com.duverge.userdata.grpc;

import org.springframework.grpc.server.service.GrpcService;

import com.duverge.userdata.error.DatabaseCapacityUnavailableException;
import com.duverge.userdata.service.WalletService;
import com.example.userdata.grpc.AssetServiceGrpc;
import com.example.userdata.grpc.BalanceRequest;
import com.example.userdata.grpc.BalanceResponse;

import io.grpc.Status;
import io.grpc.stub.StreamObserver;

@GrpcService
public class AssetServer extends AssetServiceGrpc.AssetServiceImplBase {
    private final WalletService wallet;

    public AssetServer(WalletService wallet) {
        this.wallet = wallet;
    }

    @Override
    public void getBalance(BalanceRequest request, StreamObserver<BalanceResponse> observer) {
        try {
            var balance = wallet.balance(request.getPlayerId());
            observer.onNext(BalanceResponse.newBuilder().setPlayerId(request.getPlayerId())
                    .setGold(balance.gold()).setOre(balance.ore()).build());
            observer.onCompleted();
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Unknown player").asRuntimeException());
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        }
    }
}
