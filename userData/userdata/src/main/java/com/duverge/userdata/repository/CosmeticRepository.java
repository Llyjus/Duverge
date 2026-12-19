package com.duverge.userdata.repository;

import java.util.List;

import org.springframework.data.jpa.repository.Query;
import org.springframework.data.repository.Repository;

import com.duverge.userdata.entity.PlayerCosmetic;

public interface CosmeticRepository extends Repository<PlayerCosmetic, Long> {
    interface Row {
        String getKind();
        int getCosmeticId();
    }

    @Query("""
            select c.kind as kind, c.cosmeticId as cosmeticId
            from PlayerCosmetic c join User u on c.userId = u.id
            where u.playerId = ?1 and c.cosmeticId > 0
            order by c.kind, c.cosmeticId
            """)
    List<Row> list(String playerId);

    boolean existsByUserIdAndKindAndCosmeticId(Long userId, String kind, int cosmeticId);

    PlayerCosmetic save(PlayerCosmetic grant);
}
