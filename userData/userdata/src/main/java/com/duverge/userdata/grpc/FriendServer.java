package com.duverge.userdata.grpc;

import org.springframework.grpc.server.service.GrpcService;

import com.duverge.userdata.error.DatabaseCapacityUnavailableException;
import com.duverge.userdata.service.FriendService;
import com.example.userdata.grpc.FriendChangeRequest;
import com.example.userdata.grpc.FriendChangeResponse;
import com.example.userdata.grpc.FriendListRequest;
import com.example.userdata.grpc.FriendListResponse;
import com.example.userdata.grpc.FriendServiceGrpc;

import io.grpc.Status;
import io.grpc.stub.StreamObserver;

@GrpcService
public class FriendServer extends FriendServiceGrpc.FriendServiceImplBase {
    private final FriendService friends;

    public FriendServer(FriendService friends) {
        this.friends = friends;
    }

    @Override
    public void listFriends(FriendListRequest request, StreamObserver<FriendListResponse> observer) {
        try {
            var ids = friends.list(request.getPlayerId(), request.getKind(), request.getOffset(), request.getLimit());
            observer.onNext(FriendListResponse.newBuilder().addAllPlayerIds(ids).build());
            observer.onCompleted();
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid friend list").asRuntimeException());
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        }
    }

    @Override
    public void changeFriend(FriendChangeRequest request, StreamObserver<FriendChangeResponse> observer) {
        try {
            friends.change(request.getPlayerId(), request.getTargetId(), request.getAction());
            observer.onNext(FriendChangeResponse.newBuilder().setSuccess(true).build());
            observer.onCompleted();
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid friend action").asRuntimeException());
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        } catch (IllegalStateException e) {
            observer.onError(Status.FAILED_PRECONDITION.withDescription("Friend state changed").asRuntimeException());
        }
    }
}
