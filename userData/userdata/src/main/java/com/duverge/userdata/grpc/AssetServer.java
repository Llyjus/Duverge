package com.duverge.userdata.grpc;

import org.springframework.grpc.server.service.GrpcService;

import com.duverge.userdata.error.DatabaseCapacityUnavailableException;
import com.duverge.userdata.service.CosmeticService;
import com.duverge.userdata.service.InventoryService;
import com.duverge.userdata.service.WalletService;
import com.example.userdata.grpc.AssetServiceGrpc;
import com.example.userdata.grpc.BalanceRequest;
import com.example.userdata.grpc.BalanceResponse;
import com.example.userdata.grpc.Cosmetic;
import com.example.userdata.grpc.CosmeticRequest;
import com.example.userdata.grpc.CosmeticResponse;
import com.example.userdata.grpc.InventoryItem;
import com.example.userdata.grpc.InventoryRequest;
import com.example.userdata.grpc.InventoryResponse;

import io.grpc.Status;
import io.grpc.stub.StreamObserver;

@GrpcService
public class AssetServer extends AssetServiceGrpc.AssetServiceImplBase {
    private final WalletService wallet;
    private final CosmeticService cosmetics;
    private final InventoryService inventory;

    public AssetServer(WalletService wallet, InventoryService inventory, CosmeticService cosmetics) {
        this.cosmetics = cosmetics;
        this.inventory = inventory;
        this.wallet = wallet;
    }

    @Override
    public void listCosmetics(CosmeticRequest request, StreamObserver<CosmeticResponse> observer) {
        try {
            var response = CosmeticResponse.newBuilder().setPlayerId(request.getPlayerId());
            for (var item : cosmetics.list(request.getPlayerId())) {
                response.addItems(Cosmetic.newBuilder().setKind(item.kind()).setCosmeticId(item.cosmeticId()));
            }
            observer.onNext(response.build());
            observer.onCompleted();
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Unknown player").asRuntimeException());
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        }
    }

    @Override
    public void listInventory(InventoryRequest request, StreamObserver<InventoryResponse> observer) {
        try {
            var response = InventoryResponse.newBuilder().setPlayerId(request.getPlayerId());
            for (var item : inventory.list(request.getPlayerId(), request.getOffset(), request.getLimit())) {
                response.addItems(InventoryItem.newBuilder().setItemId(item.itemId()).setName(item.name())
                        .setDescription(item.description()).setIconKey(item.iconKey())
                        .setQuantity(item.quantity()).setRarity(item.rarity()));
            }
            observer.onNext(response.build());
            observer.onCompleted();
        } catch (IllegalArgumentException e) {
            observer.onError(Status.INVALID_ARGUMENT.withDescription("Invalid inventory page").asRuntimeException());
        } catch (DatabaseCapacityUnavailableException e) {
            observer.onError(Status.RESOURCE_EXHAUSTED.withDescription("Database busy").asRuntimeException());
        }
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
